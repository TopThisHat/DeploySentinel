package analyzer

import (
	"context"

	"github.com/deploysentinel/deploysentinel/internal/model"
)

type Analyzer interface {
	Diagnose(ctx context.Context, state *model.ClusterState, patternContext string) (*model.Diagnosis, error)
}
