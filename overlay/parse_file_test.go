package overlay

import (
	"os"
	"testing"

	"github.com/erraggy/oastools/internal/fileutil"
	"github.com/stretchr/testify/require"
)

func TestParseOverlayFileRefusesNonRegularFile(t *testing.T) {
	_, err := ParseOverlayFile(os.DevNull)
	require.ErrorIs(t, err, fileutil.ErrNotRegular)
}
