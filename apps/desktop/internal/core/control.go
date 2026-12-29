package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ControlClient is a minimal Mihomo / Clash control API client. The API must
// listen on a restricted local address; any secret is sent as a bearer token.
type ControlClient struct {
	baseURL string
	secret  string
	client  *http.Client
}

// NewControlClient returns a client for the given local control endpoint.
func NewControlClient(baseURL, secret string) *ControlClient {
	return &ControlClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		secret:  secret,
		client: &http.Client{
			Timeout:   15 * time.Second,
			Transport: &http.Transport{},
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// Version returns the engine version reported by GET /version.
func (c *ControlClient) Version(ctx context.Context) (string, error) {
	var response struct {
		Version string `json:"version"`
	}
	if err := c.getJSON(ctx, "/version", &response); err != nil {
		return "", err
	}
	return response.Version, nil
}

// SelectProxy switches the named selector group to proxyName.
func (c *ControlClient) SelectProxy(ctx context.Context, group, proxyName string) error {
	body, err := json.Marshal(map[string]string{"name": proxyName})
	if err != nil {
		return err
	}
	return c.request(ctx, http.MethodPut, "/proxies/"+url.PathEscape(group), body, nil)
}

func (c *ControlClient) SelectedProxy(ctx context.Context, group string) (string, error) {
	var proxy struct {
		Now string `json:"now"`
	}
	err := c.getJSON(ctx, "/proxies/"+url.PathEscape(group), &proxy)
	return proxy.Now, err
}

// SelectUDP checks the live selector, not merely the subscription hint.
// An unsupported or stale selection must never be credited with a reply.
func (c *ControlClient) SelectUDP(ctx context.Context, group, name string) bool {
	if name == "" || name == "DIRECT" || c.SelectProxy(ctx, group, name) != nil {
		return false
	}
	var selected struct {
		Now string `json:"now"`
		UDP bool   `json:"udp"`
	}
	return c.getJSON(ctx, "/proxies/"+url.PathEscape(group), &selected) == nil && selected.Now == name && selected.UDP
}

type Activity struct {
	Upload, Download int64
	Bytes            int64
	Game             bool
	// Only counters for the selected node IDs. Do not retain destinations.
	Received map[string]int64
}

func (c *ControlClient) Activity(ctx context.Context, gameSelector string, watched ...string) (Activity, error) {
	var response struct {
		Download    int64           `json:"downloadTotal"`
		Upload      int64           `json:"uploadTotal"`
		Connections json.RawMessage `json:"connections"`
	}
	if err := c.getJSON(ctx, "/connections", &response); err != nil {
		return Activity{}, err
	}
	if response.Connections == nil {
		return Activity{}, errors.New("missing Mihomo connection data")
	}
	var connections []struct {
		Chains   []string `json:"chains"`
		Download int64    `json:"download"`
	}
	if err := json.Unmarshal(response.Connections, &connections); err != nil {
		return Activity{}, err
	}
	activity := Activity{Bytes: response.Download + response.Upload, Upload: response.Upload, Download: response.Download}
	if len(watched) > 0 {
		activity.Received = make(map[string]int64, len(watched))
		for _, id := range watched {
			activity.Received[id] = 0
		}
	}
	for _, conn := range connections {
		for _, name := range conn.Chains {
			if name == gameSelector {
				activity.Game = true
			}
			if _, ok := activity.Received[name]; ok && conn.Download > 0 {
				activity.Received[name] += conn.Download
			}
		}
	}
	return activity, nil
}

// Delay reports the measured delay in milliseconds and whether it succeeded.
// testURL is the target fetched through the proxy.
func (c *ControlClient) Delay(
	ctx context.Context,
	group, proxyName string,
	testURL string,
	timeout time.Duration,
) (int, bool, error) {
	if proxyName != "" {
		group = proxyName
	}
	query := url.Values{}
	query.Set("url", testURL)
	query.Set("expected", "204")
	query.Set("timeout", fmt.Sprintf("%d", timeout.Milliseconds()))

	var response struct {
		Delay *int `json:"delay"`
	}
	path := "/proxies/" + url.PathEscape(group) + "/delay?" + query.Encode()
	if err := c.getJSON(ctx, path, &response); err != nil {
		return 0, false, err
	}
	if response.Delay == nil || *response.Delay < 0 {
		return 0, false, nil
	}
	return *response.Delay, true, nil
}

func (c *ControlClient) getJSON(ctx context.Context, path string, target any) error {
	return c.request(ctx, http.MethodGet, path, nil, target)
}

func (c *ControlClient) request(
	ctx context.Context,
	method, path string,
	body []byte,
	target any,
) error {
	request, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if len(body) > 0 {
		request.Header.Set("Content-Type", "application/json")
	}
	if c.secret != "" {
		request.Header.Set("Authorization", "Bearer "+c.secret)
	}

	response, err := c.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("Mihomo control request returned HTTP %d", response.StatusCode)
	}
	if target == nil {
		return nil
	}
	if err := json.NewDecoder(response.Body).Decode(target); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	return nil
}
