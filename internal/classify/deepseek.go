package classify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// LLM is the chat-completion call the classifier needs; the DeepSeek client
// implements it and tests substitute a fake.
type LLM interface {
	Complete(ctx context.Context, system, user string) (content string, tokens int, err error)
}

type DeepSeek struct {
	BaseURL string
	Key     string
	Model   string
	Client  *http.Client
}

func NewDeepSeek(baseURL, key, model string) *DeepSeek {
	return &DeepSeek{BaseURL: strings.TrimRight(baseURL, "/"), Key: key, Model: model,
		Client: &http.Client{Timeout: 120 * time.Second}}
}

func (d *DeepSeek) Complete(ctx context.Context, system, user string) (string, int, error) {
	body, _ := json.Marshal(map[string]any{
		"model": d.Model,
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": user},
		},
		"response_format": map[string]string{"type": "json_object"},
		"temperature":     0.2,
		"max_tokens":      6000,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.BaseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Authorization", "Bearer "+d.Key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.Client.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", 0, err
	}
	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("deepseek http %d: %.300s", resp.StatusCode, raw)
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			TotalTokens int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", 0, fmt.Errorf("deepseek response: %w", err)
	}
	if len(out.Choices) == 0 {
		return "", out.Usage.TotalTokens, fmt.Errorf("deepseek returned no choices")
	}
	return out.Choices[0].Message.Content, out.Usage.TotalTokens, nil
}
