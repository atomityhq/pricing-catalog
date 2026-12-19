package otcevs

import "encoding/json"

// apiEnvelope is the top-level OTC Price Calculator API response.
type apiEnvelope struct {
	Response apiResponse `json:"response"`
}

type apiResponse struct {
	HTTPCode int                        `json:"httpCode"`
	Code     string                     `json:"code"`
	Message  string                     `json:"message"`
	Stats    apiStats                   `json:"stats"`
	Result   map[string]json.RawMessage `json:"result"`
}

type apiStats struct {
	Count          int `json:"count"`
	RecordsCount   int `json:"recordsCount"`
	MaxPages       int `json:"maxPages"`
	RecordsPerPage int `json:"recordsPerPage"`
	CurrentPage    int `json:"currentPage"`
}

// otcProduct is one priced row from the calculator API.
type otcProduct struct {
	ID                 string          `json:"id"`
	ProductID          string          `json:"productId"`
	ProductName        string          `json:"productName"`
	Description        string          `json:"description"`
	OpiFlavour         string          `json:"opiFlavour"`
	OSUnit             string          `json:"osUnit"`
	Currency           string          `json:"currency"`
	PriceAmount        json.RawMessage `json:"priceAmount"`
	Unit               string          `json:"unit"`
	StorageType        string          `json:"storageType"`
	ServiceType        string          `json:"serviceType"`
	ProductIDParameter string          `json:"productIdParameter"`
	ProductFamily      string          `json:"productFamily"`
	ProductCategory    string          `json:"productCategory"`
	Region             string          `json:"region"`
	FromOn             json.Number     `json:"fromOn"`
	UpTo               json.Number     `json:"upTo"`
	R12                json.RawMessage `json:"R12"`
	R24                json.RawMessage `json:"R24"`
	R36                json.RawMessage `json:"R36"`
}
