package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	table         = "products"
	maxPriceCents = 1_000_000_000
	maxNameLength = 200
	maxBodyBytes  = 64 << 10
)

var idPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

type product struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	PriceCents int64  `json:"priceCents"`
}

type apiError struct {
	status  int
	message string
}

func (e apiError) Error() string { return e.message }

var (
	errInvalid  = apiError{http.StatusBadRequest, "Invalid product"}
	errNotFound = apiError{http.StatusNotFound, "Product not found"}
)

type cefas struct {
	baseURL string
	client  *http.Client
}

func (c cefas) call(ctx context.Context, path string, payload, out any) (int, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusOK && out != nil {
		if err := json.NewDecoder(res.Body).Decode(out); err != nil {
			return 0, fmt.Errorf("decode %s response: %w", path, err)
		}
		return res.StatusCode, nil
	}
	_, _ = io.Copy(io.Discard, res.Body)
	return res.StatusCode, nil
}

func (c cefas) createTable(ctx context.Context) error {
	status, err := c.call(ctx, "/v1/tables", map[string]any{"name": table, "keySchema": map[string]string{"pk": "id"}}, nil)
	if err != nil {
		return err
	}
	if status != http.StatusCreated && status != http.StatusConflict {
		return fmt.Errorf("table creation returned HTTP %d", status)
	}
	return nil
}

func key(id string) map[string]any {
	return map[string]any{"id": map[string]string{"S": id}}
}

// write returns false when the condition fails.
func (c cefas) write(ctx context.Context, p product, condition string) (bool, error) {
	status, err := c.call(ctx, "/v1/PutItem", map[string]any{
		"table":     table,
		"condition": condition,
		"item": map[string]any{
			"id":         map[string]string{"S": p.ID},
			"name":       map[string]string{"S": p.Name},
			"priceCents": map[string]string{"N": strconv.FormatInt(p.PriceCents, 10)},
		},
	}, nil)
	switch {
	case err != nil:
		return false, err
	case status == http.StatusPreconditionFailed:
		return false, nil
	case status != http.StatusOK:
		return false, fmt.Errorf("PutItem returned HTTP %d", status)
	}
	return true, nil
}

func (c cefas) read(ctx context.Context, id string) (*product, error) {
	var res struct {
		Found *bool `json:"found"`
		Item  struct {
			Name       struct{ S *string } `json:"name"`
			PriceCents struct{ N *string } `json:"priceCents"`
		} `json:"item"`
	}
	status, err := c.call(ctx, "/v1/GetItem", map[string]any{"table": table, "key": key(id), "consistency": "strong"}, &res)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK || res.Found == nil {
		return nil, fmt.Errorf("GetItem returned HTTP %d", status)
	}
	if !*res.Found {
		return nil, nil
	}
	if res.Item.Name.S == nil || res.Item.PriceCents.N == nil {
		return nil, errors.New("stored product is missing attributes")
	}
	cents, err := strconv.ParseInt(*res.Item.PriceCents.N, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("stored priceCents: %w", err)
	}
	return &product{ID: id, Name: *res.Item.Name.S, PriceCents: cents}, nil
}

func (c cefas) delete(ctx context.Context, id string) (bool, error) {
	status, err := c.call(ctx, "/v1/DeleteItem", map[string]any{"table": table, "key": key(id), "condition": "attribute_exists(id)"}, nil)
	switch {
	case err != nil:
		return false, err
	case status == http.StatusPreconditionFailed:
		return false, nil
	case status != http.StatusOK:
		return false, fmt.Errorf("DeleteItem returned HTTP %d", status)
	}
	return true, nil
}

// parseProduct validates a request body. When id is empty, it is read from the body.
func parseProduct(body []byte, id string) (product, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil || fields == nil {
		return product{}, errInvalid
	}
	if id == "" {
		if err := json.Unmarshal(fields["id"], &id); err != nil {
			return product{}, errInvalid
		}
	}
	var name string
	if err := json.Unmarshal(fields["name"], &name); err != nil {
		return product{}, errInvalid
	}
	// ParseInt rejects quoted, fractional, and exponent forms, so only JSON integers pass.
	cents, err := strconv.ParseInt(string(fields["priceCents"]), 10, 64)
	if err != nil || !idPattern.MatchString(id) || strings.TrimSpace(name) == "" ||
		utf8.RuneCountInString(name) > maxNameLength || cents < 0 || cents > maxPriceCents {
		return product{}, errInvalid
	}
	return product{ID: id, Name: name, PriceCents: cents}, nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func fail(w http.ResponseWriter, err error) {
	var apiErr apiError
	if errors.As(err, &apiErr) {
		writeJSON(w, apiErr.status, map[string]string{"error": apiErr.message})
		return
	}
	log.Printf("CefasDB request failed: %v", err)
	writeJSON(w, http.StatusBadGateway, map[string]string{"error": "CefasDB request failed"})
}

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		return nil, errInvalid
	}
	return body, nil
}

func routes(db cefas) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, db.baseURL+"/readyz", nil)
		if err == nil {
			res, err := db.client.Do(req)
			if err == nil {
				res.Body.Close()
				if res.StatusCode == http.StatusOK {
					w.WriteHeader(http.StatusNoContent)
					return
				}
			}
		}
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "CefasDB is not ready"})
	})
	mux.HandleFunc("POST /products", func(w http.ResponseWriter, r *http.Request) {
		body, err := readBody(w, r)
		if err != nil {
			fail(w, err)
			return
		}
		p, err := parseProduct(body, "")
		if err != nil {
			fail(w, err)
			return
		}
		created, err := db.write(r.Context(), p, "attribute_not_exists(id)")
		if err != nil {
			fail(w, err)
			return
		}
		if !created {
			fail(w, apiError{http.StatusConflict, "Product already exists"})
			return
		}
		w.Header().Set("Location", "/products/"+p.ID)
		writeJSON(w, http.StatusCreated, p)
	})
	mux.HandleFunc("GET /products/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !idPattern.MatchString(id) {
			fail(w, errNotFound)
			return
		}
		p, err := db.read(r.Context(), id)
		if err == nil && p == nil {
			err = errNotFound
		}
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, p)
	})
	mux.HandleFunc("PUT /products/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !idPattern.MatchString(id) {
			fail(w, errNotFound)
			return
		}
		body, err := readBody(w, r)
		if err != nil {
			fail(w, err)
			return
		}
		p, err := parseProduct(body, id)
		if err != nil {
			fail(w, err)
			return
		}
		updated, err := db.write(r.Context(), p, "attribute_exists(id)")
		if err == nil && !updated {
			err = errNotFound
		}
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, p)
	})
	mux.HandleFunc("DELETE /products/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !idPattern.MatchString(id) {
			fail(w, errNotFound)
			return
		}
		deleted, err := db.delete(r.Context(), id)
		if err == nil && !deleted {
			err = errNotFound
		}
		if err != nil {
			fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

func env(key, fallback string) string {
	if value, ok := os.LookupEnv(key); ok {
		return value
	}
	return fallback
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db := cefas{
		baseURL: strings.TrimRight(env("CEFAS_URL", "http://127.0.0.1:8080"), "/"),
		client:  &http.Client{Timeout: 5 * time.Second},
	}
	if err := db.createTable(ctx); err != nil {
		log.Fatalf("CefasDB setup failed: %v", err)
	}

	server := &http.Server{
		Addr:              env("HOST", "127.0.0.1") + ":" + env("PORT", "8083"),
		Handler:           routes(db),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	log.Printf("Listening on http://%s", server.Addr)
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
