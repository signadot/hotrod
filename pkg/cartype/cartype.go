// Package cartype defines the car types a rider can request.
package cartype

import (
	"fmt"
	"strings"
)

// Type is a car type requested by a rider and dispatched to a driver.
type Type string

const (
	Standard Type = "Standard"
	XL       Type = "XL"
	Lux      Type = "Lux"
)

// Parse normalizes a car type from a request or Kafka message. An empty value
// defaults to Standard so older clients and in-flight messages still work.
func Parse(s string) (Type, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "standard":
		return Standard, nil
	case "xl":
		return XL, nil
	case "lux":
		return Lux, nil
	}
	return "", fmt.Errorf("unknown car type %q (supported: Standard, XL, Lux)", s)
}
