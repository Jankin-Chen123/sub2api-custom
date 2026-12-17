package service

import (
	"github.com/stretchr/testify/require"
	"os"
	"testing"
)

func TestCangyuanPublicCatalogFixture(t *testing.T) {
	path := os.Getenv("CANGYUAN_PRICING_FIXTURE")
	if path == "" {
		t.Skip("optional captured public pricing feed")
	}
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	models, err := parseCangyuanCatalog(raw)
	require.NoError(t, err)
	rows, err := cangyuanPriceRows(models, nil)
	require.NoError(t, err)
	require.NotEmpty(t, rows)
	for _, row := range rows {
		require.GreaterOrEqual(t, row.Automatic, row.Cost)
	}
	t.Logf("validated %d admin price rows", len(rows))
	for _, m := range models {
		t.Logf("%s %+v", m.Model, m.Channels)
	}
}
