package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

const table = "go_audit_events"

type attribute struct {
	S string `json:"S"`
}

type auditEvent struct {
	Tenant string `json:"tenant"`
	At     string `json:"at"`
	Action string `json:"action"`
}

func post(client *http.Client, endpoint, path string, payload any, want int, out any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	resp, err := client.Post(endpoint+path, "application/json", bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != want && !(path == "/v1/tables" && resp.StatusCode == http.StatusConflict) {
		return fmt.Errorf("%s: expected HTTP %d, got %s", path, want, resp.Status)
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	return nil
}

func run(endpoint string) error {
	client := &http.Client{Timeout: 5 * time.Second}
	if err := post(client, endpoint, "/v1/tables", map[string]any{
		"name": table, "keySchema": map[string]string{"pk": "tenant", "sk": "at"},
	}, http.StatusCreated, nil); err != nil {
		return err
	}
	for _, event := range []auditEvent{
		{"acme", "2026-01-10T10:00:00Z", "login"},
		{"acme", "2026-01-10T11:00:00Z", "export"},
		{"acme", "2026-01-11T00:00:00Z", "logout"},
		{"other", "2026-01-10T10:00:00Z", "login"},
	} {
		if err := post(client, endpoint, "/v1/PutItem", map[string]any{
			"table": table, "item": map[string]attribute{
				"tenant": {event.Tenant}, "at": {event.At}, "action": {event.Action},
			},
		}, http.StatusOK, nil); err != nil {
			return err
		}
	}
	var result struct {
		Items []map[string]attribute `json:"items"`
	}
	if err := post(client, endpoint, "/v1/Query", map[string]any{
		"table": table, "pkValue": attribute{"acme"},
		"skLow": attribute{"2026-01-10T00:00:00Z"}, "skHigh": attribute{"2026-01-11T00:00:00Z"},
		"consistency": "strong",
	}, http.StatusOK, &result); err != nil {
		return err
	}
	if result.Items == nil {
		return fmt.Errorf("/v1/Query: expected an items array")
	}
	events := make([]auditEvent, 0, len(result.Items))
	for _, item := range result.Items {
		event := auditEvent{item["tenant"].S, item["at"].S, item["action"].S}
		if event.Tenant == "" || event.At == "" || event.Action == "" {
			return fmt.Errorf("/v1/Query: invalid audit document")
		}
		events = append(events, event)
	}
	return json.NewEncoder(os.Stdout).Encode(events)
}

func main() {
	endpoint := os.Getenv("CEFAS_URL")
	if endpoint == "" {
		endpoint = "http://127.0.0.1:8080"
	}
	if err := run(strings.TrimRight(endpoint, "/")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
