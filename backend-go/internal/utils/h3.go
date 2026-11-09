package utils

import (
	"math"

	"github.com/dimchansky/h3-go"
)

// DefaultH3Index is the fallback H3 index when coordinates are invalid or omitted.
const DefaultH3Index = "893da164ebfffff"

// DefaultResolution is the default H3 hexagonal grid resolution (9 corresponds to ~0.1 km²).
const DefaultResolution = 9

// LatLngToCell converts latitude and longitude coordinates into an Uber H3 cell index string.
// If res <= 0 or res > 15, DefaultResolution (9) is used.
// If lat/lng are out of standard bounds ([-90, 90] for lat, [-180, 180] for lng, or NaN/Inf),
// or if calculation fails, DefaultH3Index is returned.
func LatLngToCell(lat, lng float64, res int) string {
	if math.IsNaN(lat) || math.IsInf(lat, 0) || math.IsNaN(lng) || math.IsInf(lng, 0) {
		return DefaultH3Index
	}
	if lat < -90.0 || lat > 90.0 || lng < -180.0 || lng > 180.0 {
		return DefaultH3Index
	}

	if res <= 0 || res > 15 {
		res = DefaultResolution
	}

	coord := h3.LatLngDegs(lat, lng)
	cell, err := h3.LatLngToCell(coord, res)
	if err != nil {
		return DefaultH3Index
	}

	return cell.String()
}
