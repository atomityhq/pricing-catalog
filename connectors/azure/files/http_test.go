package files

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type mockTransport func(*http.Request) (*http.Response, error)

func (m mockTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return m(req)
}

func mockResponse(req *http.Request, status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
		Request:    req,
	}
}

func TestPagination(t *testing.T) {
	c := New()
	calls := 0

	c.client.Transport = mockTransport(func(req *http.Request) (*http.Response, error) {
		calls++

		if calls == 1 {
			return mockResponse(req, 200,
				`{"Items":[],"NextPageLink":"https://prices.azure.com/api/retail/prices?page=2"}`,
			), nil
		}

		return mockResponse(req, 200,
			`{"Items":[],"NextPageLink":null}`,
		), nil
	})

	_, err := c.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	if calls != 2 {
		t.Errorf("expected 2 requests, got %d", calls)
	}
}

func TestAPIError(t *testing.T) {
	c := New()

	c.client.Transport = mockTransport(func(req *http.Request) (*http.Response, error) {
		return mockResponse(req, 503, "Service unavailable"), nil
	})

	_, err := c.Fetch(context.Background())
	if err == nil {
		t.Fatal("expected an HTTP error")
	}
}

func TestInvalidJSON(t *testing.T) {
	c := New()

	c.client.Transport = mockTransport(func(req *http.Request) (*http.Response, error) {
		return mockResponse(req, 200, "{invalid"), nil
	})

	_, err := c.Fetch(context.Background())
	if err == nil {
		t.Fatal("expected a JSON decoding error")
	}
}
