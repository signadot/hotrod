package frontend

import "github.com/signadot/hotrod/pkg/cartype"

type DispatchRequest struct {
	SessionID         uint
	RequestID         uint
	PickupLocationID  uint
	DropoffLocationID uint
	CarType           cartype.Type `json:"carType"`
}
