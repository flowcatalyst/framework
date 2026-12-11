package workflowdet_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/flowcatalyst/framework/go/cmd/fwvet/workflowdet"
)

func TestWorkflowDeterminismAnalyzer(t *testing.T) {
	t.Parallel()
	analysistest.Run(t, analysistest.TestData(), workflowdet.Analyzer, "a")
}
