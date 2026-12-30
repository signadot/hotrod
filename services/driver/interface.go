package driver

import (
	"github.com/signadot/hotrod/pkg/cartype"
	"github.com/signadot/hotrod/services/location"
)

type DispatchRequest struct {
	PickupLocation  *location.Location `json:"pickupLocation"`
	DropoffLocation *location.Location `json:"dropoffLocation"`
	CarType         cartype.Type       `json:"carType"`
}

type Driver struct {
	DriverID    string
	Coordinates string
	CarType     cartype.Type
}
