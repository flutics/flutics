package server

import (
	"github.com/meadow-platform/meadow/internal/core"
	"gopkg.in/yaml.v3"
)

type exportConfigResponse struct {
	YAML     string   `json:"yaml"`
	Warnings []string `json:"warnings,omitempty"`
}

func exportResponse(exp *core.ExportedConfig) (exportConfigResponse, error) {
	b, err := yaml.Marshal(exp.Document)
	if err != nil {
		return exportConfigResponse{}, &core.Error{Status: 500, Msg: "could not serialize config"}
	}
	return exportConfigResponse{YAML: string(b), Warnings: exp.Warnings}, nil
}

// exportWorkspaceConfig returns the editable workspace state as a meadow/v1
// document that re-applies as an all-noop.
func (s *Server) exportWorkspaceConfig(c *Ctx) error {
	exp, err := s.Svc.ExportWorkspaceConfig(c.R.Context(), c.WS.ID, c.WS.Slug)
	if err != nil {
		return err
	}
	out, err := exportResponse(exp)
	if err != nil {
		return err
	}
	return c.OK(out)
}

// exportInstanceConfig returns instance branding only.
func (s *Server) exportInstanceConfig(c *Ctx) error {
	exp, err := s.Svc.ExportInstanceConfig(c.R.Context())
	if err != nil {
		return err
	}
	out, err := exportResponse(exp)
	if err != nil {
		return err
	}
	return c.OK(out)
}
