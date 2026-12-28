package subscription

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"time"
)

// Each source gets its own deadline once it leaves the bounded work queue.
const (
	RefreshTimeout     = 60 * time.Second
	RefreshConcurrency = 8
)

var (
	ErrInvalidFetchURL    = errors.New("subscription URL is invalid")
	ErrForbiddenFetchHost = errors.New("subscription host is forbidden")
	ErrTooManyRedirects   = errors.New("subscription redirect limit exceeded")
	ErrFetchStatus        = errors.New("subscription fetch returned an unsuccessful status")
)

// FetchOptions configures downloading one subscription.
type FetchOptions struct {
	// Transport is optional. When nil, a per-request public transport is used.
	Transport http.RoundTripper
	// LookupHost is an optional SSRF-check hook. Defaults to the system
	// resolver. Tests override it to avoid real DNS.
	LookupHost     func(ctx context.Context, host string) ([]netip.Addr, error)
	DialContext    func(ctx context.Context, network, address string) (net.Conn, error)
	MaxBytes       int64
	UserAgent      string
	NoCDN          bool // Only affects built-in public sources.
	githubContents bool
	httpsOnly      bool
}

// Validators apply to the previously fetched final URL only.
type Validators struct {
	Digest       string `json:"digest,omitempty"`
	URL          string
	ETag         string
	LastModified string
}

// Fetched is the result of downloading and parsing one subscription.
type Fetched struct {
	Format Format
	Nodes  []Node
}

// Fetch downloads a subscription URL and returns its normalized nodes. It
// re-validates every redirect target for scheme and forbidden addresses, and
// rejects oversized or unsuccessful responses.
func Fetch(ctx context.Context, rawURL string, options FetchOptions) (Fetched, error) {
	data, err := fetchContent(ctx, rawURL, options)
	if err != nil {
		return Fetched{}, err
	}
	nodes, err := Parse(data)
	if err != nil {
		return Fetched{}, err
	}
	return Fetched{Format: Detect(data), Nodes: nodes}, nil
}

func fetchContent(ctx context.Context, rawURL string, options FetchOptions) ([]byte, error) {
	data, _, _, err := fetchContentWithValidators(ctx, rawURL, options, Validators{})
	return data, err
}

// NewPublicTransport lets a single refresh batch reuse verified HTTPS
// connections. Each new dial still validates every address before use.
func NewPublicTransport(options FetchOptions) *http.Transport {
	dial := options.DialContext
	if dial == nil {
		dial = (&net.Dialer{Timeout: 5 * time.Second}).DialContext
	}
	return &http.Transport{
		ForceAttemptHTTP2:   true,
		IdleConnTimeout:     15 * time.Second,
		TLSHandshakeTimeout: 6 * time.Second,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			addresses, err := ResolvePublicWith(ctx, host, options.LookupHost)
			if err != nil {
				return nil, err
			}
			for _, ip := range addresses {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				connection, err := dial(ctx, network, net.JoinHostPort(ip.String(), port))
				if err == nil {
					return connection, nil
				}
			}
			return nil, errors.New("subscription connection failed")
		},
	}
}

func fetchContentWithValidators(ctx context.Context, rawURL string, options FetchOptions, previous Validators) ([]byte, Validators, bool, error) {
	if err := validateFetchDestination(ctx, mustParseFetchURL(rawURL), options.LookupHost); err != nil {
		return nil, Validators{}, false, err
	}

	maxBytes := options.MaxBytes
	if maxBytes <= 0 {
		maxBytes = MaximumSubscriptionBytes
	}
	transport := options.Transport
	if transport == nil {
		direct := NewPublicTransport(options)
		defer direct.CloseIdleConnections()
		transport = direct
	}
	finalURL := rawURL
	client := &http.Client{
		Transport: transport,
		Timeout:   RefreshTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return ErrTooManyRedirects
			}
			if options.httpsOnly && req.URL.Scheme != "https" {
				return ErrInvalidFetchURL
			}
			if options.githubContents {
				selectRawContent(req)
			}
			setValidators(req, previous)
			finalURL = req.URL.String()
			return validateFetchDestination(ctx, req.URL, options.LookupHost)
		},
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, Validators{}, false, ErrInvalidFetchURL
	}
	if options.githubContents {
		selectRawContent(request)
	}
	setValidators(request, previous)
	finalURL = request.URL.String()
	if options.UserAgent != "" {
		request.Header.Set("User-Agent", options.UserAgent)
	}

	response, err := client.Do(request)
	if err != nil {
		return nil, Validators{}, false, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotModified && finalURL == previous.URL &&
		(previous.ETag != "" || previous.LastModified != "") {
		return nil, previous, true, nil
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return nil, Validators{}, false, fmt.Errorf("%w: %d", ErrFetchStatus, response.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	if err != nil {
		return nil, Validators{}, false, err
	}
	if int64(len(data)) > maxBytes {
		return nil, Validators{}, false, ErrOversized
	}
	return data, Validators{
		URL: finalURL, ETag: response.Header.Get("ETag"),
		LastModified: response.Header.Get("Last-Modified"),
	}, false, nil
}

func setValidators(request *http.Request, previous Validators) {
	request.Header.Del("If-None-Match")
	request.Header.Del("If-Modified-Since")
	if request.URL.String() != previous.URL {
		return
	}
	if previous.ETag != "" {
		request.Header.Set("If-None-Match", previous.ETag)
	}
	if previous.LastModified != "" {
		request.Header.Set("If-Modified-Since", previous.LastModified)
	}
}

// ResolvePublic returns the validated addresses to use for the actual dial.
func ResolvePublic(ctx context.Context, host string) ([]netip.Addr, error) {
	return ResolvePublicWith(ctx, host, nil)
}

func ResolvePublicWith(ctx context.Context, host string, lookup func(context.Context, string) ([]netip.Addr, error)) ([]netip.Addr, error) {
	if lookup == nil {
		lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
	}
	addrs, err := lookup(ctx, host)
	if err != nil || len(addrs) == 0 {
		return nil, errors.New("host resolution failed")
	}
	for _, address := range addrs {
		if isForbiddenIP(address.Unmap()) {
			return nil, ErrForbiddenFetchHost
		}
	}
	return addrs, nil
}

func mustParseFetchURL(rawURL string) *url.URL {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return &url.URL{}
	}
	return parsed
}

func validateFetchDestination(
	ctx context.Context,
	parsed *url.URL,
	lookup func(ctx context.Context, host string) ([]netip.Addr, error),
) error {
	if parsed == nil || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.Hostname() == "" || parsed.User != nil {
		return ErrInvalidFetchURL
	}
	if lookup == nil {
		lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
	}
	addresses, err := lookup(ctx, parsed.Hostname())
	if err != nil {
		return fmt.Errorf("resolve subscription host: %w", err)
	}
	for _, address := range addresses {
		if isForbiddenIP(address) {
			return ErrForbiddenFetchHost
		}
	}
	return nil
}
