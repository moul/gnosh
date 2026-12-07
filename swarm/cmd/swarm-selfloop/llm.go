package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
)

// client calls an OpenAI-compatible chat completions endpoint.
type client struct {
	base, model, key string
	http             *http.Client
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatReply struct {
	Choices []struct {
		Message chatMessage `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

// chat sends a system and a user message and returns the answer's text and
// the tokens the API's usage field reports.
func (c *client) chat(ctx context.Context, system, user string) (string, int, error) {
	body, err := json.Marshal(map[string]any{
		"model":       c.model,
		"temperature": 0.2,
		"messages":    []chatMessage{{Role: "system", Content: system}, {Role: "user", Content: user}},
	})
	if err != nil {
		return "", 0, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(c.base, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return "", 0, err
	}
	if resp.StatusCode/100 != 2 {
		return "", 0, fmt.Errorf("chat: HTTP %d: %s", resp.StatusCode, clip(string(data), 500))
	}
	var r chatReply
	if err := json.Unmarshal(data, &r); err != nil {
		return "", 0, fmt.Errorf("chat: %w", err)
	}
	tokens := r.Usage.TotalTokens
	if tokens == 0 {
		tokens = r.Usage.PromptTokens + r.Usage.CompletionTokens
	}
	if len(r.Choices) == 0 {
		return "", tokens, errors.New("chat: no choice in the answer")
	}
	return r.Choices[0].Message.Content, tokens, nil
}

var thinkBlock = regexp.MustCompile(`(?s)<think>.*?</think>`)

// decodeJSON finds the JSON value in a model answer (which may wrap it in
// a think block, a code fence or prose) and decodes it into v.
func decodeJSON(text string, v any) error {
	text = thinkBlock.ReplaceAllString(text, "")
	start := strings.IndexAny(text, "{[")
	if start < 0 {
		return errors.New("no JSON in the answer")
	}
	closer := byte('}')
	if text[start] == '[' {
		closer = ']'
	}
	end := strings.LastIndexByte(text, closer)
	if end < start {
		return errors.New("unterminated JSON in the answer")
	}
	return json.Unmarshal([]byte(text[start:end+1]), v)
}

// clip cuts s to at most n bytes.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n[clipped]"
}

// tail keeps the last n bytes of s.
func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "[clipped]\n" + s[len(s)-n:]
}
