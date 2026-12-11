package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type bearerTransport struct {
	token string
	base  http.RoundTripper
}

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(r)
}
func smoke(ctx context.Context, args []string) error {
	f := flag.NewFlagSet("smoke", flag.ContinueOnError)
	endpoint := f.String("url", "http://127.0.0.1:18444/mcp", "private MCP URL")
	tokenFile := f.String("token-file", "", "consumer bearer token file")
	fixture := f.String("fixture", "", "authorized fixture path")
	deviceID := f.String("device-id", "", "explicit target in registry mode; omit for single-device pilot")
	ca := f.String("ca", "", "WAN test CA")
	cert := f.String("cert", "", "WAN consumer cert")
	key := f.String("key", "", "WAN consumer key")
	if err := f.Parse(args); err != nil {
		return err
	}
	u, err := url.Parse(*endpoint)
	if err != nil || u.User != nil || u.Host == "" || u.Path != "/mcp" || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("invalid MCP endpoint")
	}
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.Proxy = nil
	if u.Scheme == "https" {
		if *cert != "" || *key != "" || *ca != "" {
			cfg, err := loadTLS(*cert, *key, *ca, false)
			if err != nil {
				return err
			}
			base.TLSClientConfig = cfg
		} else {
			base.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		}
	} else if u.Scheme != "http" || loopback(u.Host) != nil {
		return errors.New("non-loopback MCP requires verified HTTPS")
	}
	token, err := readToken(*tokenFile)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "cloudpiercer-smoke", Version: "0.0.1"}, nil)
	remote, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: *endpoint, HTTPClient: &http.Client{Transport: bearerTransport{token: token, base: base}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, DisableStandaloneSSE: true, MaxRetries: -1}, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	if err != nil {
		return err
	}
	defer remote.Close()
	list, err := remote.ListTools(ctx, nil)
	if err != nil {
		return err
	}
	var result *mcp.CallToolResult
	if *deviceID == "" {
		if len(list.Tools) != 1 || list.Tools[0].Name != "read_file" {
			return errors.New("unexpected pilot tools")
		}
		result, err = remote.CallTool(ctx, &mcp.CallToolParams{Name: "read_file", Arguments: map[string]any{"path": *fixture}})
	} else {
		have := make(map[string]bool)
		for _, tool := range list.Tools {
			have[tool.Name] = true
		}
		if !have["list_devices"] || !have["list_device_tools"] || !have["call_device_tool"] {
			return errors.New("unexpected registry tools")
		}
		catalog, e := remote.CallTool(ctx, &mcp.CallToolParams{Name: "list_device_tools", Arguments: map[string]any{"device_id": *deviceID}})
		if e != nil {
			return e
		}
		if catalog == nil || catalog.IsError || len(catalog.Content) != 1 {
			return errors.New("device catalog unavailable")
		}
		text, ok := catalog.Content[0].(*mcp.TextContent)
		if !ok {
			return errors.New("unexpected device catalog content")
		}
		var tools []*mcp.Tool
		if e := json.Unmarshal([]byte(text.Text), &tools); e != nil {
			return e
		}
		if len(tools) != 1 || tools[0].Name != "read_file" {
			return errors.New("unexpected fixture grant")
		}
		result, err = remote.CallTool(ctx, &mcp.CallToolParams{Name: "call_device_tool", Arguments: map[string]any{"device_id": *deviceID, "name": "read_file", "arguments": map[string]any{"path": *fixture}}})
	}
	if err != nil {
		return err
	}
	if result.IsError {
		return errors.New("read_file failed")
	}
	b, err := json.Marshal(result)
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}
