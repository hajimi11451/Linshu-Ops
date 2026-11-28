package opencode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client talks to OpenCode v2.2.5's authenticated /api/* REST endpoints.
type Client struct {
	baseURL  string
	password string
	http     *http.Client
}

func NewClient(baseURL, password string) *Client {
	return &Client{
		baseURL:  strings.TrimRight(baseURL, "/"),
		password: password,
		http:     &http.Client{Timeout: 30 * time.Second},
	}
}

type OCSession struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Location struct {
		Directory string `json:"directory"`
	} `json:"location"`
}

type OCMessage struct {
	ID      string `json:"id"`
	Type    string `json:"type"` // "user" | "assistant" | "idle" | ...
	Outcome string `json:"outcome"`
	Finish  string `json:"finish"`
	Time    struct {
		Created   int64 `json:"created"`
		Completed int64 `json:"completed"`
	} `json:"time"`
	Content []OCPart `json:"content"`
}

type OCPart struct {
	Type  string `json:"type"` // "text" | "reasoning" | "tool"
	ID    string `json:"id"`
	Name  string `json:"name"`
	Text  string `json:"text"`
	State *struct {
		Status   string         `json:"status"`
		Input    map[string]any `json:"input"`
		Metadata map[string]any `json:"metadata"`
		Content  []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"state"`
}

type OCPermission struct {
	ID         string `json:"id"`
	Permission string `json:"permission"`
}

func (c *Client) doJSON(ctx context.Context, method, path, directory string, body any, out any) error {
	var bodyReader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(b)
	}

	reqURL := c.baseURL + path
	req, err := http.NewRequestWithContext(ctx, method, reqURL, bodyReader)
	if err != nil {
		return err
	}
	req.SetBasicAuth("opencode", c.password)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if directory != "" {
		req.Header.Set("x-opencode-directory", directory)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("opencode %s %s HTTP %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode opencode response: %w", err)
		}
	}
	return nil
}

// CreateSession creates a workspace-isolated OpenCode session locked to workspaceDir.
func (c *Client) CreateSession(ctx context.Context, title, workspaceDir string) (OCSession, error) {
	payload := map[string]any{
		"title": title,
		"location": map[string]string{
			"directory": workspaceDir,
		},
	}
	var resp struct {
		Data OCSession `json:"data"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/session", workspaceDir, payload, &resp); err != nil {
		return OCSession{}, err
	}
	return resp.Data, nil
}

// ListSessions returns sessions scoped strictly to workspaceDir.
func (c *Client) ListSessions(ctx context.Context, workspaceDir string) ([]OCSession, error) {
	path := "/api/session?directory=" + url.QueryEscape(workspaceDir)
	var resp struct {
		Data []OCSession `json:"data"`
	}
	if err := c.doJSON(ctx, http.MethodGet, path, workspaceDir, nil, &resp); err != nil {
		return nil, err
	}
	return resp.Data, nil
}

// SendPrompt submits a user turn to an OpenCode session and returns the created user message ID.
func (c *Client) SendPrompt(ctx context.Context, sessionID, workspaceDir, text string) (string, error) {
	var resp struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/session/"+url.PathEscape(sessionID)+"/prompt", workspaceDir, map[string]any{
		"text": text,
	}, &resp)
	return resp.Data.ID, err
}

// ListMessages returns messages for sessionID (newest first in OpenCode v2.2.5).
func (c *Client) ListMessages(ctx context.Context, sessionID, workspaceDir string) ([]OCMessage, error) {
	var resp struct {
		Data []OCMessage `json:"data"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/session/"+url.PathEscape(sessionID)+"/message", workspaceDir, nil, &resp)
	return resp.Data, err
}

// Interrupt aborts an in-flight OpenCode turn.
func (c *Client) Interrupt(ctx context.Context, sessionID, workspaceDir string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/session/"+url.PathEscape(sessionID)+"/interrupt", workspaceDir, map[string]any{}, nil)
}

// ListPendingPermissions checks whether OpenCode paused waiting for a local permission decision.
func (c *Client) ListPendingPermissions(ctx context.Context, sessionID, workspaceDir string) ([]OCPermission, error) {
	var resp struct {
		Data []OCPermission `json:"data"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/session/"+url.PathEscape(sessionID)+"/permission", workspaceDir, nil, &resp)
	return resp.Data, err
}

// RejectPermission denies any unexpected local host tool permission prompt (defense-in-depth).
func (c *Client) RejectPermission(ctx context.Context, sessionID, permID, workspaceDir string) error {
	path := fmt.Sprintf("/api/session/%s/permission/%s/reply", url.PathEscape(sessionID), url.PathEscape(permID))
	return c.doJSON(ctx, http.MethodPost, path, workspaceDir, map[string]any{
		"reply": "reject",
	}, nil)
}
