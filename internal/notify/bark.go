package notify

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

// Message is a channel-neutral notification.
type Message struct {
	Title string
	Body  string
	URL   string
	// Level: "active", "timeSensitive" or "passive".
	Level string
}

// Notifier delivers a message to the reader's phone.
type Notifier interface {
	Send(ctx context.Context, m Message) error
}

type Bark struct {
	BaseURL string
	Key     string
	Icon    string
	Group   string
	Client  *http.Client
}

func NewBark(baseURL, key, icon string) *Bark {
	return &Bark{BaseURL: strings.TrimRight(baseURL, "/"), Key: key, Icon: icon, Group: "WorldRadar",
		Client: &http.Client{Timeout: 15 * time.Second}}
}

func (b *Bark) Send(ctx context.Context, m Message) error {
	payload := map[string]string{
		"device_key": b.Key,
		"title":      m.Title,
		"body":       m.Body,
		"group":      b.Group,
		"level":      m.Level,
	}
	if m.URL != "" {
		payload["url"] = m.URL
	}
	if b.Icon != "" {
		payload["icon"] = b.Icon
	}
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.BaseURL+"/push", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := b.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var out struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &out)
	if resp.StatusCode != http.StatusOK || out.Code != 200 {
		return fmt.Errorf("bark http %d code %d: %s", resp.StatusCode, out.Code, out.Message)
	}
	return nil
}
