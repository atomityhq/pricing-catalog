// checks that your connector works with Atomity’s standard pipeline using the saved JSON.
package files

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"testing"

	"pricing-catalog/pkg/connector"
	"pricing-catalog/pkg/connector/testkit"
)

type fixtureTransport struct {
	data []byte
}

func (f fixtureTransport) RoundTrip(
	req *http.Request,
) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(bytes.NewReader(f.data)),
		Request:    req,
	}, nil
}

func TestConnectorContract(t *testing.T) {
	data, err := os.ReadFile("testdata/retail_prices.json")
	if err != nil {
		t.Fatal(err)
	}

	testkit.AssertConnectorContract(
		t,
		func() connector.Connector {
			c := New()
			c.client.Transport = fixtureTransport{data: data}
			return c
		},
	)
}
