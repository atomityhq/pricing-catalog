package cloudrun

import (
	"fmt"
	"strconv"
	"strings"
)

func formatPrice(price unitPrice) (string, error) {
	if price.Units < 0 {
		return "", fmt.Errorf("units cannot be negative")
	}
	if price.Nanos < 0 || price.Nanos >= 1_000_000_000 {
		return "", fmt.Errorf("nano units must be between 0 and 1000_000_000 excluded")
	}

	unitsStr := strconv.FormatInt(price.Units, 10)
	if price.Nanos == 0 {
		return unitsStr, nil
	}
	nanos := fmt.Sprintf("%09d", price.Nanos)
	nanoStr := strings.TrimRight(nanos, "0")
	return unitsStr + "." + nanoStr, nil

}
