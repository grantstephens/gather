package newsletter

import (
	"os"
	"testing"

	"github.com/grantstephens/gather/internal/testutil"
)

func TestMain(m *testing.M) {
	code := m.Run()
	testutil.Cleanup()
	os.Exit(code)
}
