package bootstrap

import (
	"context"
	"path/filepath"

	"github.com/ShitBot-Team/ShitBotUltra/internal/securefs"
	"github.com/ShitBot-Team/ShitBotUltra/internal/updating"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/update"
)

func (e *Engine) ConfigureUpdates(options *update.Options) error {
	if options == nil {
		return nil
	}
	service, err := updating.New(e.ctx, e.Dir, *options, func(ctx context.Context, id string) (string, string, error) {
		database, err := e.DB.Snapshot(ctx, filepath.Join(e.Dir, "backups"), "before-update-"+id)
		if err != nil {
			return "", "", err
		}
		configuration := filepath.Join(e.Dir, "backups", "before-update-"+id+".yaml")
		doc, err := e.ConfigStore.Read()
		if err != nil {
			return "", "", err
		}
		if err := securefs.AtomicWrite(configuration, []byte(doc.Text)); err != nil {
			return "", "", err
		}
		return database, configuration, nil
	}, e.Events.Publish)
	if err != nil {
		return err
	}
	e.Updates = service
	return nil
}
