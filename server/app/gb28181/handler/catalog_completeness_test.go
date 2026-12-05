package handler

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"uvplatform.com/uvp-gb28181/app/gb28181/manscdp"
)

func TestCatalogAggregationRequiresExplicitConsistentCompleteTotalsToReconcile(t *testing.T) {
	const device = "catalog-completeness-device"
	first := catalogResponseBody(1, 2, device, "37011200001310000001")
	second := catalogResponseBody(1, 2, device, "37011200001310000002")
	for _, test := range []struct {
		name          string
		bodies        [][]byte
		authoritative bool
	}{
		{"complete chunks", [][]byte{first, second}, true},
		{"duplicate chunks", [][]byte{first, first, second}, true},
		{"explicit empty", [][]byte{catalogResponseBody(1, 0, device)}, true},
		{"missing total", [][]byte{[]byte(strings.Replace(string(first), "<SumNum>2</SumNum>", "", 1))}, false},
		{"missing empty total", [][]byte{[]byte(strings.Replace(string(catalogResponseBody(1, 0, device)), "<SumNum>0</SumNum>", "", 1))}, false},
		{"conflicting total", [][]byte{first, catalogResponseBody(1, 1, device, "37011200001310000002")}, false},
		{"excess items", [][]byte{catalogResponseBody(1, 1, device, "37011200001310000001", "37011200001310000002")}, false},
		{"zero with items", [][]byte{catalogResponseBody(1, 0, device, "37011200001310000001")}, false},
		{"negative total", [][]byte{catalogResponseBody(1, -1, device)}, false},
		{"invalid chunk count", [][]byte{[]byte(strings.Replace(string(catalogResponseBody(1, 1, device, "37011200001310000001")), `Num="1"`, `Num="2"`, 1))}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			aggregator := &catalogAggregator{cache: make(map[catalogAggregateKey]*catalogBucket)}
			defer aggregator.reset()
			var done, authoritative bool
			for index, body := range test.bodies {
				resp, err := manscdp.ParseCatalogResponse(body)
				require.NoError(t, err)
				_, _, _, done, authoritative = aggregator.add(resp)
				if index < len(test.bodies)-1 {
					require.False(t, done)
				}
			}
			require.True(t, done, "compatibility ingestion must still finish")
			require.Equal(t, test.authoritative, authoritative)
		})
	}
}
