package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParse(t *testing.T) {
	input := `
# comment
INDEX_NAME=wiki_pages
export SEARCH_HTTP_ADDR = ":8082"
`
	got, err := Parse(strings.NewReader(input))
	require.NoError(t, err)
	assert.Equal(t, "wiki_pages", got["INDEX_NAME"])
	assert.Equal(t, ":8082", got["SEARCH_HTTP_ADDR"])
}

func TestLookupFloat(t *testing.T) {
	t.Setenv("SEARCH_TITLE_BOOST", "2.5")
	got, ok, err := LookupFloat("SEARCH_TITLE_BOOST")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, 2.5, got)

	t.Setenv("SEARCH_TITLE_BOOST", "nope")
	_, _, err = LookupFloat("SEARCH_TITLE_BOOST")
	require.Error(t, err)

	t.Setenv("SEARCH_TITLE_BOOST", "")
	_, ok, err = LookupFloat("SEARCH_TITLE_BOOST")
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestLoadEnvDoesNotOverrideProcess(t *testing.T) {
	t.Setenv("INDEX_NAME", "from-process")
	path := filepath.Join(t.TempDir(), ".env")
	require.NoError(t, os.WriteFile(path, []byte("INDEX_NAME=from-file\nSEARCH_HTTP_ADDR=:8082\n"), 0o600))
	t.Cleanup(func() {
		assert.NoError(t, os.Unsetenv("SEARCH_HTTP_ADDR"))
	})
	require.NoError(t, LoadEnv(path))
	assert.Equal(t, "from-process", os.Getenv("INDEX_NAME"))
	assert.Equal(t, ":8082", os.Getenv("SEARCH_HTTP_ADDR"))
}
