package utils_test

import (
	"testing"

	"reviewpedia-backend/internal/utils"
)

func TestLatLngToCell_Delhi(t *testing.T) {
	lat := 28.7041
	lng := 77.1025
	res := 9

	cell := utils.LatLngToCell(lat, lng, res)
	expected := "893da18c333ffff"
	if cell != expected {
		t.Fatalf("expected cell %s, got %s", expected, cell)
	}
}

func TestLatLngToCell_DefaultResolution(t *testing.T) {
	lat := 28.7041
	lng := 77.1025

	cell := utils.LatLngToCell(lat, lng, 0)
	expected := "893da18c333ffff"
	if cell != expected {
		t.Fatalf("expected cell %s for default resolution, got %s", expected, cell)
	}
}

func TestLatLngToCell_InvalidCoordinatesFallback(t *testing.T) {
	// Out of range coordinates should fallback gracefully
	cell := utils.LatLngToCell(999.0, 999.0, 9)
	expected := utils.DefaultH3Index
	if cell != expected {
		t.Fatalf("expected fallback %s, got %s", expected, cell)
	}
}
