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
	for _, m := range models {
		t.Logf("%s %+v", m.Model, m.Channels)
	}
}
