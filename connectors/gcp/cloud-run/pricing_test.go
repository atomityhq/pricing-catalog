package cloudrun

import "testing"

func TestFormatPrice(t *testing.T) {
	tests := []struct {
		name    string
		price   unitPrice
		want    string
		wantErr bool
	}{
		{name: "zero", price: unitPrice{}, want: "0"},
		{name: "whole_number", price: unitPrice{Units: 15}, want: "15"},
		{name: "smallest_fraction", price: unitPrice{Nanos: 1}, want: "0.000000001"},
		{name: "trailing_zeros", price: unitPrice{Nanos: 18_000}, want: "0.000018"},
		{name: "mixed_price", price: unitPrice{Units: 12, Nanos: 500_000_000}, want: "12.5"},
		{name: "max_nanos", price: unitPrice{Nanos: 999_999_999}, want: "0.999999999"},
		{name: "invalid_nanos", price: unitPrice{Nanos: 1_000_000_000}, wantErr: true},
		{name: "negative_units", price: unitPrice{Units: -1}, wantErr: true},
		{name: "negative_nanos", price: unitPrice{Nanos: -1}, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := formatPrice(tt.price)
			if (err != nil) != tt.wantErr {
				t.Fatalf("formatPrice(%+v) error = %v, wantErr %t", tt.price, err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("formatPrice(%+v) = %q, want %q", tt.price, got, tt.want)
			}
		})
	}
}
