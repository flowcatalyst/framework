package writeboundary_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/flowcatalyst/framework/go/cmd/fwvet/writeboundary"
)

func TestWriteBoundary(t *testing.T) {
	t.Parallel()
	analysistest.Run(t, analysistest.TestData()+"/src/a", writeboundary.Analyzer, "./...")
}
