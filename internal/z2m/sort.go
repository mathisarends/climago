package z2m

import (
	"cmp"
	"slices"
	"strings"
)

func SortSensors(sensors []Sensor) {
	slices.SortFunc(sensors, func(a, b Sensor) int {
		return cmp.Or(
			cmp.Compare(strings.ToLower(a.FriendlyName), strings.ToLower(b.FriendlyName)),
			cmp.Compare(a.IEEEAddress, b.IEEEAddress),
		)
	})
}
