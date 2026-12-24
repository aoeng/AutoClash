package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"autoclash/apps/desktop/internal/core"
	"autoclash/apps/desktop/internal/probe"
	"autoclash/apps/desktop/internal/routing"
	"autoclash/apps/desktop/internal/selection"
	"autoclash/apps/desktop/internal/session"
	"autoclash/apps/desktop/internal/storage"
	"autoclash/apps/desktop/internal/subscription"
)

type statusResponse struct {
	App         string `json:"app"`
	Service     string `json:"service"`
	Tunnel      string `json:"tunnel"`
	Explanation string `json:"explanation"`
}

type selectionRequest struct {
	NetworkID    string                `json:"network_id"`
	RoundID      string                `json:"round_id"`
	ManualNodeID string                `json:"manual_node_id,omitempty"`
	Candidates   []selection.Candidate `json:"candidates"`
}

type selectionResponse struct {
	Found       bool                 `json:"found"`
	Mode        string               `json:"mode"`
	Tunnel      string               `json:"tunnel"`
	Explanation string               `json:"explanation"`
	Node        *selection.Candidate `json:"node,omitempty"`
}

type roundSourceRequest struct {
	SourceID string              `json:"source_id"`
	Nodes    []subscription.Node `json:"nodes"`
}

type roundRequest struct {
	NetworkID string               `json:"network_id"`
	RoundID   string               `json:"round_id"`
	Sources   []roundSourceRequest `json:"sources"`
}

type aggregatedNodeResponse struct {
	Node      subscription.Node `json:"node"`
	SourceIDs []string          `json:"source_ids"`
}

type probeResultResponse struct {
	Fingerprint   string `json:"fingerprint"`
	Succeeded     bool   `json:"succeeded"`
	LatencyMillis int    `json:"latency_ms"`
	Err           string `json:"err,omitempty"`
}

type roundResponse struct {
	Found       bool                     `json:"found"`
	Mode        string                   `json:"mode"`
	Tunnel      string                   `json:"tunnel"`
	Explanation string                   `json:"explanation"`
	Selected    *selection.Candidate     `json:"selected,omitempty"`
	Nodes       []aggregatedNodeResponse `json:"nodes"`
	Results     []probeResultResponse    `json:"results"`
}

type importRequest struct {
	URL string `json:"url"`
}

type importResponse struct {
	Format      string              `json:"format"`
	Nodes       []subscription.Node `json:"nodes"`
	Explanation string              `json:"explanation"`
}

type ruleNormalizeRequest struct {
	Rules []ruleInput `json:"rules"`
}

type ruleInput struct {
	Domain string `json:"domain"`
	Kind   string `json:"kind"`
}

type ruleNormalizeItem struct {
	Domain string `json:"domain"`
	Kind   string `json:"kind"`
	Error  string `json:"error,omitempty"`
}

type ruleNormalizeResponse struct {
	Rules       []ruleNormalizeItem `json:"rules"`
	Explanation string              `json:"explanation"`
}

type mihomoConfigRequest struct {
	Rules []ruleInput `json:"rules"`
}

type mihomoConfigResponse struct {
	Config      string `json:"config"`
	Tunnel      string `json:"tunnel"`
	Explanation string `json:"explanation"`
}

func main() {
	address := flag.String("listen", "127.0.0.1:48732", "local preview service address")
	historyPath := flag.String("history", "", "probe history file (empty keeps history in memory)")
	flag.Parse()

	if !isLocalAddress(*address) {
		fmt.Fprintln(os.Stderr, "the development preview can only bind 127.0.0.1, localhost, or [::1]")
		os.Exit(2)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthHandler)
	mux.HandleFunc("POST /v1/preview/selection", selectNodeHandler)
	mux.HandleFunc("POST /v1/preview/rules/normalize", normalizeRulesHandler)
	mux.HandleFunc("POST /v1/preview/mihomo-config", mihomoConfigHandler)
	history := probe.NewHistory(20)
	var historyStore *storage.HistoryStore
	if *historyPath != "" {
		store, err := storage.OpenHistoryStore(*historyPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "unable to open history store %q: %v\n", *historyPath, err)
		} else {
			historyStore = store
			history.Restore(store.Snapshot())
		}
	}
	tcpProber := probe.TCPProber{}
	mux.HandleFunc("POST /v1/preview/round", func(w http.ResponseWriter, r *http.Request) {
		roundHandler(w, r, history, tcpProber)
	})
	mux.HandleFunc("POST /v1/preview/import", func(w http.ResponseWriter, r *http.Request) {
		importHandler(w, r, nil, nil)
	})

	server := &http.Server{
		Addr:              *address,
		Handler:           withLocalOriginPolicy(mux),
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      5 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	fmt.Fprintf(os.Stderr, "AutoClash local development preview listening on http://%s. VPN tunnel remains disconnected.\n", *address)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	serverErrors := make(chan error, 1)
	go func() { serverErrors <- server.ListenAndServe() }()

	select {
	case err := <-serverErrors:
		if !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintln(os.Stderr, "local preview service failed:", err)
			os.Exit(1)
		}
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			fmt.Fprintln(os.Stderr, "stop local preview service:", err)
			os.Exit(1)
		}
		if historyStore != nil {
			if err := historyStore.Save(history.Snapshot()); err != nil {
				fmt.Fprintln(os.Stderr, "unable to persist probe history:", err)
			}
		}
	}
}

func healthHandler(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, statusResponse{
		App:         "AutoClash",
		Service:     "local-preview-ready",
		Tunnel:      "not-connected",
		Explanation: "This local selection API is for development previews. A real VPN tunnel and OS routing have not been implemented.",
	})
}

func selectNodeHandler(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var request selectionRequest
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&request); err != nil {
		http.Error(w, "invalid selection request", http.StatusBadRequest)
		return
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		http.Error(w, "selection request must contain one JSON value", http.StatusBadRequest)
		return
	}

	winner, found, err := selection.SelectBest(request.Candidates, request.NetworkID, request.RoundID)
	if err != nil {
		http.Error(w, "unable to evaluate selection round", http.StatusBadRequest)
		return
	}
	if !found {
		writeJSON(w, http.StatusOK, selectionResponse{
			Mode:        "direct",
			Tunnel:      "not-connected",
			Explanation: "No successful VPN node is available in this local preview round.",
		})
		return
	}

	mode := "automatic-preview"
	if request.ManualNodeID != "" {
		for _, candidate := range request.Candidates {
			if candidate.ID == request.ManualNodeID &&
				candidate.NetworkID == request.NetworkID &&
				candidate.RoundID == request.RoundID &&
				candidate.ProbeSucceeded &&
				candidate.LatencyMillis >= 0 &&
				validSuccessRate(candidate.RecentSuccessRate) {
				winner = candidate
				mode = "manual-preview"
				break
			}
		}
	}

	writeJSON(w, http.StatusOK, selectionResponse{
		Found:       true,
		Mode:        mode,
		Tunnel:      "not-connected",
		Explanation: "Node selection is a development preview and does not indicate an active proxy tunnel.",
		Node:        &winner,
	})
}

func roundHandler(w http.ResponseWriter, r *http.Request, history *probe.History, prober probe.Prober) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var request roundRequest
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&request); err != nil {
		http.Error(w, "invalid round request", http.StatusBadRequest)
		return
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		http.Error(w, "round request must contain one JSON value", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(request.NetworkID) == "" ||
		strings.TrimSpace(request.RoundID) == "" {
		http.Error(w, "network_id and round_id are required", http.StatusBadRequest)
		return
	}

	sources := make([]session.SourceNodes, 0, len(request.Sources))
	for _, source := range request.Sources {
		sources = append(sources, session.SourceNodes{
			SourceID: source.SourceID,
			Nodes:    source.Nodes,
		})
	}

	outcome, err := session.Run(r.Context(), sources, session.Params{
		NetworkID: request.NetworkID,
		RoundID:   request.RoundID,
	}, history, prober)
	if err != nil {
		http.Error(w, "unable to run probe round", http.StatusInternalServerError)
		return
	}

	response := roundResponse{
		Found:       outcome.Found,
		Mode:        outcome.Mode,
		Tunnel:      "not-connected",
		Explanation: "Node aggregation and probing are local previews; the VPN tunnel and OS routing remain disconnected.",
		Nodes:       buildAggregatedResponse(outcome.Aggregated),
		Results:     buildProbeResponse(outcome.Results),
	}
	if outcome.Found {
		winner := outcome.Selected
		response.Selected = &winner
	}
	writeJSON(w, http.StatusOK, response)
}

func buildAggregatedResponse(nodes []session.AggregatedNode) []aggregatedNodeResponse {
	response := make([]aggregatedNodeResponse, 0, len(nodes))
	for _, node := range nodes {
		response = append(response, aggregatedNodeResponse{
			Node:      node.Node,
			SourceIDs: node.SourceIDs,
		})
	}
	return response
}

func buildProbeResponse(results []probe.Result) []probeResultResponse {
	response := make([]probeResultResponse, 0, len(results))
	for _, result := range results {
		response = append(response, probeResultResponse{
			Fingerprint:   result.Node.Fingerprint,
			Succeeded:     result.Outcome.Succeeded,
			LatencyMillis: result.Outcome.LatencyMillis,
			Err:           result.Outcome.Err,
		})
	}
	return response
}

func importHandler(
	w http.ResponseWriter,
	r *http.Request,
	transport http.RoundTripper,
	lookup func(context.Context, string) ([]netip.Addr, error),
) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var request importRequest
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&request); err != nil {
		http.Error(w, "invalid import request", http.StatusBadRequest)
		return
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		http.Error(w, "import request must contain one JSON value", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(request.URL) == "" {
		http.Error(w, "url is required", http.StatusBadRequest)
		return
	}

	fetched, err := subscription.Fetch(r.Context(), request.URL, subscription.FetchOptions{
		Transport:  transport,
		LookupHost: lookup,
	})
	if err != nil {
		switch {
		case errors.Is(err, subscription.ErrInvalidFetchURL),
			errors.Is(err, subscription.ErrForbiddenFetchHost),
			errors.Is(err, subscription.ErrTooManyRedirects):
			http.Error(w, err.Error(), http.StatusBadRequest)
		default:
			http.Error(w, "unable to import subscription", http.StatusBadGateway)
		}
		return
	}

	writeJSON(w, http.StatusOK, importResponse{
		Format:      fetched.Format.String(),
		Nodes:       fetched.Nodes,
		Explanation: "Subscription content was fetched and normalized locally; no VPN tunnel is connected.",
	})
}

func normalizeRulesHandler(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var request ruleNormalizeRequest
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&request); err != nil {
		http.Error(w, "invalid rules request", http.StatusBadRequest)
		return
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		http.Error(w, "rules request must contain one JSON value", http.StatusBadRequest)
		return
	}

	items := make([]ruleNormalizeItem, 0, len(request.Rules))
	for _, input := range request.Rules {
		kind, err := routing.ParseKind(input.Kind)
		if err != nil {
			items = append(items, ruleNormalizeItem{
				Domain: input.Domain,
				Kind:   "exact",
				Error:  err.Error(),
			})
			continue
		}
		rule, err := routing.Parse(input.Domain, kind)
		item := ruleNormalizeItem{Domain: input.Domain, Kind: kind.String()}
		if err != nil {
			item.Error = err.Error()
		} else {
			item.Domain = rule.Domain
			item.Kind = rule.Kind.String()
		}
		items = append(items, item)
	}

	writeJSON(w, http.StatusOK, ruleNormalizeResponse{
		Rules:       items,
		Explanation: "Domain rules are normalized locally for preview. No VPN routing has been applied.",
	})
}

func mihomoConfigHandler(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var request mihomoConfigRequest
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&request); err != nil {
		http.Error(w, "invalid mihomo config request", http.StatusBadRequest)
		return
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		http.Error(w, "mihomo config request must contain one JSON value", http.StatusBadRequest)
		return
	}

	rules := make([]routing.Rule, 0, len(request.Rules))
	for _, input := range request.Rules {
		kind, err := routing.ParseKind(input.Kind)
		if err != nil {
			kind = routing.KindExact
		}
		rule, err := routing.Parse(input.Domain, kind)
		if err != nil {
			continue
		}
		rules = append(rules, rule)
	}

	generated, err := core.Generate(core.Config{
		Controller:   "127.0.0.1:9090",
		SelectorName: "proxy",
		Rules:        rules,
	})
	if err != nil {
		http.Error(w, "unable to generate mihomo config", http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusOK, mihomoConfigResponse{
		Config:      string(generated),
		Tunnel:      "not-connected",
		Explanation: "Generated a Mihomo configuration preview with TUN, domain rules and a DIRECT fallback. The engine and OS VPN are not started.",
	})
}

func withLocalOriginPolicy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && origin != "http://localhost" && origin != "http://127.0.0.1" {
			http.Error(w, "cross-origin requests are not supported by this local service", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func isLocalAddress(address string) bool {
	host, port, err := net.SplitHostPort(address)
	if err != nil || port == "" {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func validSuccessRate(rate float64) bool {
	return !math.IsNaN(rate) && !math.IsInf(rate, 0) && rate >= 0 && rate <= 1
}
