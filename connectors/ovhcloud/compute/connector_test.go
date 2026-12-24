package ovhcloudcompute

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"pricing-catalog/pkg/connector"
	"pricing-catalog/pkg/connector/testkit"
)

func TestConnectorContract(t *testing.T) {
	records := testkit.AssertConnectorContract(t, func() connector.Connector {
		data, err := os.ReadFile(fixturePath)
		if err != nil {
			t.Fatalf("read fixture: %v", err)
		}
		return New(WithReader(bytes.NewReader(data)))
	})

	if len(records) != 105 {
		t.Fatalf("len(records) = %d, want 105", len(records))
	}
}

func TestConnectorName(t *testing.T) {
	if got := New().Name(); got != connectorName {
		t.Fatalf("Name() = %q, want %q", got, connectorName)
	}
}

func TestFetchFromHTTP(t *testing.T) {
	fixture := readFixture(t)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write(fixture); err != nil {
			t.Errorf("write response: %v", err)
		}
	}))
	defer server.Close()

	c := New(WithHTTPClient(server.Client()), WithSourceURL(server.URL))

	records, err := c.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(records) != 105 {
		t.Fatalf("len(records) = %d, want 105", len(records))
	}
	if records[0].Source.URL != server.URL {
		t.Fatalf("source url = %q, want %q", records[0].Source.URL, server.URL)
	}
}

func TestFetchHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "nope", http.StatusInternalServerError)
	}))
	defer server.Close()

	c := New(WithHTTPClient(server.Client()), WithSourceURL(server.URL))

	_, err := c.Fetch(context.Background())
	if err == nil {
		t.Fatal("Fetch succeeded, want error")
	}

	var sourceErr *connector.SourceError
	if !errors.As(err, &sourceErr) {
		t.Fatalf("error = %T, want *connector.SourceError", err)
	}
}

func TestFetchCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	c := New(WithReader(bytes.NewReader(readFixture(t))))

	_, err := c.Fetch(ctx)
	if err == nil {
		t.Fatal("Fetch succeeded, want error")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}

func TestFetchRejectsMalformedPayload(t *testing.T) {
	c := New(WithReader(bytes.NewReader([]byte(`{"addons":`))))

	_, err := c.Fetch(context.Background())
	if err == nil {
		t.Fatal("Fetch succeeded, want error")
	}

	var sourceErr *connector.SourceError
	if !errors.As(err, &sourceErr) {
		t.Fatalf("error = %T, want *connector.SourceError", err)
	}
}

func TestNewAppliesOptions(t *testing.T) {
	client := &http.Client{}
	c := New(
		WithHTTPClient(client),
		WithSourceURL("https://example.invalid/catalog"),
		WithReader(bytes.NewReader(readFixture(t))),
	)

	if c.httpClient != client {
		t.Fatal("WithHTTPClient did not set client")
	}
	if c.sourceURL != "https://example.invalid/catalog" {
		t.Fatalf("sourceURL = %q", c.sourceURL)
	}
	if c.reader == nil {
		t.Fatal("WithReader did not set reader")
	}

	// Nil and blank options leave defaults untouched.
	New(WithHTTPClient(nil), WithSourceURL("   "))
}
