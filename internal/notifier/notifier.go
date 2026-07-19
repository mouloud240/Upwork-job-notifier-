package notifier

import (
	"context"

	"github.com/mouloud/upwork-tracker/internal/model"
)

type INotifier interface {
	Notify(ctx context.Context, job model.Job) error
	Name() string
}
