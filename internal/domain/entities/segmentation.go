// Package entities defines core domain types and constants for user segmentation.
package entities

import (
	"encoding/json"
	"errors"
)

// SegmentationType represents the type of segmentation.
// Using a custom type instead of string prevents invalid values at compile time.
type SegmentationType string

const (
	SegTypeSpecialty SegmentationType = "specialty"
	SegTypeDrug      SegmentationType = "drug"
	SegTypePatient   SegmentationType = "patient"
)

// ErrUnknownSegmentationType is returned when a segmentation type is not recognized.
var ErrUnknownSegmentationType = errors.New("unknown segmentation type")

// IsValid checks if the segmentation type is valid.
func (t SegmentationType) IsValid() bool {
	switch t {
	case SegTypeSpecialty, SegTypeDrug, SegTypePatient:
		return true
	}
	return false
}

// Segmentation represents a single segmentation item.
type Segmentation struct {
	ID   string
	Type SegmentationType
	Name string
	Data json.RawMessage
}
