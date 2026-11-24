package cmd

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/providers"
	"github.com/caarlos0/log"
	"golang.org/x/sync/errgroup"
)

type availableUpdate struct {
	binary  *config.Binary
	release *providers.ReleaseInfo
}

const defaultUpdateParallelism = 10

// updateCheck is the outcome of checking one binary. failure is only set when
// the caller asked to continue past errors.
type updateCheck struct {
	update  *availableUpdate
	failure error
}

// collectAvailableUpdates checks every unpinned binary for a newer release,
// in path order. With continueOnError, a failed check is returned per binary;
// otherwise the first failure aborts discovery.
func collectAvailableUpdates(bins map[string]*config.Binary, continueOnError bool, parallelism int) ([]availableUpdate, map[*config.Binary]error, error) {
	if parallelism <= 0 {
		parallelism = defaultUpdateParallelism
	}

	paths := slices.Sorted(maps.Keys(bins))
	checks := make([]updateCheck, len(paths))

	group, ctx := errgroup.WithContext(context.Background())
	group.SetLimit(parallelism)
	for i, path := range paths {
		b := bins[path]
		if b.Pinned || ctx.Err() != nil {
			continue
		}
		group.Go(func() error {
			update, err := checkForUpdate(b)
			if err != nil && !continueOnError {
				return err
			}
			checks[i] = updateCheck{update: update, failure: err}
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return nil, nil, err
	}

	updates := make([]availableUpdate, 0, len(paths))
	failures := map[*config.Binary]error{}
	for i, check := range checks {
		switch {
		case check.failure != nil:
			failures[bins[paths[i]]] = check.failure
		case check.update != nil:
			updates = append(updates, *check.update)
		}
	}
	return updates, failures, nil
}

func checkForUpdate(b *config.Binary) (*availableUpdate, error) {
	provider, err := newProvider(b.URL, b.Provider)
	if err != nil {
		return nil, fmt.Errorf("Error while creating provider for %v: %w", b.Path, err)
	}
	log.Debugf("Using provider '%s' for '%s'", provider.GetID(), b.URL)

	release, err := getLatestVersion(b, provider)
	if err != nil || release == nil {
		return nil, err
	}
	return &availableUpdate{binary: b, release: release}, nil
}
