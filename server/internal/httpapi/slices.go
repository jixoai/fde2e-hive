package httpapi

import (
	"sort"

	"github.com/danielgtaylor/huma/v2"
)

// sliceRegistrar wires one domain's operations onto the huma API.
type sliceRegistrar func(humaAPI huma.API, a *api)

// sliceRegistrars collects per-domain slices. Each slice file calls
// registerAPISlice in init, which keeps the shared wiring in server.go
// untouched while several slices are developed in parallel. Names are sorted
// before registration so the emitted OpenAPI document is reproducible.
var sliceRegistrars = map[string]sliceRegistrar{}

func registerAPISlice(name string, register sliceRegistrar) {
	if name == "" || register == nil {
		panic("httpapi: empty slice registration")
	}
	if _, exists := sliceRegistrars[name]; exists {
		panic("httpapi: duplicate slice registration: " + name)
	}
	sliceRegistrars[name] = register
}

func registerSlices(humaAPI huma.API, a *api) {
	names := make([]string, 0, len(sliceRegistrars))
	for name := range sliceRegistrars {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		sliceRegistrars[name](humaAPI, a)
	}
}
