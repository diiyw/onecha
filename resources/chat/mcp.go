package chat

import (
	"context"
	"encoding/json"
	"net/http"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mcpClient struct {
	http    *http.Client
	session *mcp.ClientSession
}

func newMCPClient() *mcpClient { return &mcpClient{http: &http.Client{Timeout: time.Minute}} }

func (c *mcpClient) connect(ctx context.Context, endpoint string) error {
	var transport mcp.Transport
	if strings.HasPrefix(endpoint, "[") {
		if runtime.GOOS == "ios" || runtime.GOOS == "android" {
			return appError("error.mcpHTTPOnly")
		}
		var argv []string
		if err := json.Unmarshal([]byte(endpoint), &argv); err != nil || len(argv) == 0 || argv[0] == "" {
			return appError("error.mcpStdio")
		}
		transport = &mcp.CommandTransport{Command: exec.Command(argv[0], argv[1:]...)}
	} else {
		transport = &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: c.http, DisableStandaloneSSE: true, MaxRetries: -1, MaxEventSize: maxResourceBytes}
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "Onecha", Version: "1.0"}, &mcp.ClientOptions{Capabilities: &mcp.ClientCapabilities{}})
	session, err := client.Connect(ctx, transport, nil)
	c.session = session
	return err
}

func (c *mcpClient) listTools(ctx context.Context, endpoint string) ([]tool, error) {
	if err := c.connect(ctx, endpoint); err != nil {
		return nil, err
	}
	defer c.session.Close()
	return listMCPTools(ctx, c.session)
}

func listMCPTools(ctx context.Context, session *mcp.ClientSession) ([]tool, error) {
	var found []tool
	for t, err := range session.Tools(ctx, nil) {
		if err != nil {
			return nil, err
		}
		schema, err := json.Marshal(t.InputSchema)
		if err != nil {
			return nil, err
		}
		found = append(found, tool{Name: t.Name, Description: t.Description, Schema: schema})
	}
	return found, nil
}

func callMCPTool(ctx context.Context, clients map[string]*mcpClient, entry tool, args json.RawMessage) (string, error) {
	client := clients[entry.URL]
	if client == nil {
		client = newMCPClient()
		if err := client.connect(ctx, entry.URL); err != nil {
			return "", err
		}
		clients[entry.URL] = client
	}
	result, err := client.session.CallTool(ctx, &mcp.CallToolParams{Name: entry.Name, Arguments: args})
	if err != nil {
		return "", err
	}
	var toolErr error
	if result.IsError {
		toolErr = appError("error.mcpCall", entry.Name)
	}
	if len(result.Content) == 1 && result.StructuredContent == nil {
		if content, ok := result.Content[0].(*mcp.TextContent); ok {
			return content.Text, toolErr
		}
	}
	data, err := json.Marshal(result)
	if err != nil {
		return "", err
	}
	return string(data), toolErr
}

// Refresh the catalog offered on the next model request in this turn.
func (r *toolRuntime) refreshMCP(ctx context.Context) {
	for alias, t := range r.tools {
		if t.Server != "" {
			delete(r.tools, alias)
		}
	}
	for _, p := range r.plugins {
		servers := p.mcpServers()
		if !p.Enabled || len(servers) == 0 {
			continue
		}
		found, err := discoverServerTools(ctx, servers, false)
		for _, t := range found {
			addMCPTool(r.tools, t)
		}
		r.status[p.key()] = ""
		if err != nil {
			r.status[p.key()] = err.Error()
		}
	}
}
