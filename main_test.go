package main

import "testing"

func TestParseProductAcceptsValidProduct(t *testing.T) {
	got, err := parseProduct([]byte(`{"id":"pen-01","name":"Blue pen","priceCents":299}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if got != (product{ID: "pen-01", Name: "Blue pen", PriceCents: 299}) {
		t.Fatalf("unexpected product %+v", got)
	}
}

func TestParseProductUsesPathIDForUpdates(t *testing.T) {
	got, err := parseProduct([]byte(`{"id":"ignored","name":"Pen","priceCents":0}`), "pen-01")
	if err != nil || got.ID != "pen-01" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestParseProductRejectsInvalidBodies(t *testing.T) {
	for _, body := range []string{
		``, `null`, `[]`, `{}`,
		`{"id":"pen 01","name":"Pen","priceCents":1}`,
		`{"id":"pen","name":"  ","priceCents":1}`,
		`{"id":"pen","name":"Pen","priceCents":"1"}`,
		`{"id":"pen","name":"Pen","priceCents":1.5}`,
		`{"id":"pen","name":"Pen","priceCents":-1}`,
		`{"id":"pen","name":"Pen","priceCents":1000000001}`,
	} {
		if _, err := parseProduct([]byte(body), ""); err != errInvalid {
			t.Errorf("%s: got %v, want errInvalid", body, err)
		}
	}
}
