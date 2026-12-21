package files

import "testing"

func TestPricingDimensions(t *testing.T) {
	cases := []struct {
		meter string
		want  string
	}{
		{"Premium LRS Snapshots", "snapshot"},
		{"Premium LRS Burst Transactions", "burst_transactions"},
		{"SSD LRS Provisioned Storage", "provisioned_storage"},
		{"SSD LRS Provisioned IOPS", "provisioned_iops"},
		{"SSD LRS Provisioned Throughput MiBPS", "provisioned_throughput"},
		{"HDD LRS Overflow Snapshot Usage", "overflow_snapshot"},
		{"HDD LRS Soft-Deleted Usage", "soft_deleted"},
	}

	for _, tc := range cases {
		t.Run(tc.meter, func(t *testing.T) {
			if got := pricingDimension(tc.meter); got != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestRedundancyAndFreeAllowance(t *testing.T) {
	item := PriceItem{
		ProductName: "Azure Files Provisioned v2",
		SKUName:     "SSD ZRS",
		MeterName:   "SSD ZRS Provisioned IOPS Free",
	}

	dims := pricingDimensions(item)

	if dims["redundancy"] != "zrs" {
		t.Error("expected ZRS redundancy")
	}

	if dims["storage_type"] != "ssd" {
		t.Error("expected SSD storage")
	}

	if dims["allowance"] != "free" {
		t.Error("expected free allowance")
	}
}
