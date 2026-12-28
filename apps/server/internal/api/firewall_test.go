package api

import (
	"slices"
	"testing"
)

func TestPanelPorts(t *testing.T) {
	for _, test := range []struct {
		host, port string
		want       []int
	}{
		{"0.0.0.0", "4000", []int{4000}},
		{"::", "8443", []int{8443}},
		{"127.0.0.1", "4000", []int{80, 443}},
		{"localhost", "4000", []int{80, 443}},
		{"0.0.0.0", "http", nil},
	} {
		if got, err := PanelPorts(test.host, test.port); !slices.Equal(got, test.want) || (err != nil) != (test.want == nil) {
			t.Errorf("%s:%s: %v %v", test.host, test.port, got, err)
		}
	}
}
