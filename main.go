package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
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

func seed(client *http.Client, endpoint string) error {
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
	return nil
}

func query(client *http.Client, endpoint string) ([]auditEvent, error) {
	var result struct {
		Items []map[string]attribute `json:"items"`
	}
	if err := post(client, endpoint, "/v1/Query", map[string]any{
		"table": table, "pkValue": attribute{"acme"},
		"skLow": attribute{"2026-01-10T00:00:00Z"}, "skHigh": attribute{"2026-01-11T00:00:00Z"},
		"consistency": "strong",
	}, http.StatusOK, &result); err != nil {
		return nil, err
	}
	if result.Items == nil {
		return nil, fmt.Errorf("/v1/Query: expected an items array")
	}
	events := make([]auditEvent, 0, len(result.Items))
	for _, item := range result.Items {
		event := auditEvent{item["tenant"].S, item["at"].S, item["action"].S}
		if event.Tenant == "" || event.At == "" || event.Action == "" {
			return nil, fmt.Errorf("/v1/Query: invalid audit document")
		}
		events = append(events, event)
	}
	return events, nil
}

func run(endpoint string, serve bool) error {
	client := &http.Client{Timeout: 3 * time.Second}
	if err := seed(client, endpoint); err != nil {
		return err
	}
	if !serve {
		events, err := query(client, endpoint)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(events)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /audit", func(w http.ResponseWriter, _ *http.Request) {
		events, err := query(client, endpoint)
		if err != nil {
			log.Printf("Audit query failed: %v", err)
			http.Error(w, "CefasDB read failed", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(events); err != nil {
			log.Printf("Writing audit response failed: %v", err)
		}
	})
	server := &http.Server{Addr: ":8080", Handler: mux, ReadHeaderTimeout: 3 * time.Second}
	log.Printf("Serving the audit timeline on %s", server.Addr)
	return server.ListenAndServe()
}

func main() {
	endpoint := os.Getenv("CEFAS_URL")
	if endpoint == "" {
		endpoint = "http://127.0.0.1:8080"
	}
	serve := len(os.Args) == 2 && os.Args[1] == "--serve"
	if err := run(strings.TrimRight(endpoint, "/"), serve); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
