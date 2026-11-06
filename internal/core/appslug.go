package core

import (
	"context"
)

func (s *Service) appBySlugInWorkspace(ctx context.Context, wsID, slug string) (*AppInfo, error) {
	rows, err := s.DB.Query(ctx, appSelect+` where a.workspace_id = $1 and a.slug = $2`, wsID, slug)
	if err != nil {
		return nil, err
	}
	apps, err := s.scanApps(ctx, rows)
	if err != nil {
		return nil, err
	}
	if len(apps) == 0 {
		return nil, ErrNotFound
	}
	s.fillFolderPath(ctx, apps[0])
	return apps[0], nil
}

func (s *Service) appInfoByID(ctx context.Context, appID string) (*AppInfo, error) {
	rows, err := s.DB.Query(ctx, appSelect+` where a.id = $1`, appID)
	if err != nil {
		return nil, err
	}
	apps, err := s.scanApps(ctx, rows)
	if err != nil {
		return nil, err
	}
	if len(apps) == 0 {
		return nil, ErrNotFound
	}
	s.fillFolderPath(ctx, apps[0])
	return apps[0], nil
}

func (s *Service) slugUsedInOtherWorkspace(ctx context.Context, wsID, slug string) (bool, error) {
	var ok bool
	err := s.DB.QueryRow(ctx, `select exists(select 1 from meadow.apps where slug = $1 and workspace_id <> $2)`, slug, wsID).Scan(&ok)
	return ok, err
}
