package manifest

import (
	"strings"
	"time"
)

// Uploads gates all runtime upload endpoints for an app. Without uploads.enabled,
// upload routes return 403 even when actions declare file arguments.
type Uploads struct {
	Enabled   bool                   `json:"enabled,omitempty" yaml:"enabled"`
	Retention string                 `json:"retention,omitempty" yaml:"retention"` // default for slots
	Slots     map[string]*UploadSlot `json:"slots,omitempty" yaml:"slots"`
}

// UploadSlot is a declared upload endpoint (keyed by field name or action.field).
type UploadSlot struct {
	MimeTypes        []string `json:"mime_types,omitempty" yaml:"mime_types"`
	Extensions       []string `json:"extensions,omitempty" yaml:"extensions"`
	MaxBytes         int      `json:"max_bytes,omitempty" yaml:"max_bytes"`
	MaxFilesPerActor int      `json:"max_files_per_actor,omitempty" yaml:"max_files_per_actor"`
	Retention        string   `json:"retention,omitempty" yaml:"retention"`
	AllowInternal    bool     `json:"allow_internal,omitempty" yaml:"allow_internal"`
	AllowExternal    bool     `json:"allow_external,omitempty" yaml:"allow_external"`
	AllowAnonymous   bool     `json:"allow_anonymous,omitempty" yaml:"allow_anonymous"`
	RequireLinkToken bool     `json:"require_link_token,omitempty" yaml:"require_link_token"`
}

// FileUploadPolicy is the effective policy for one upload field.
type FileUploadPolicy struct {
	MimeTypes        []string
	Extensions       []string
	MaxBytes         int
	MaxFilesPerActor int
	Retention        time.Duration
	AllowInternal    bool
	AllowExternal    bool
	AllowAnonymous   bool
	RequireLinkToken bool
}

const defaultUploadRetention = 24 * time.Hour

// UploadsOn is true when the app has opted in to file uploads.
func (m *Manifest) UploadsOn() bool {
	return m != nil && m.Uploads != nil && m.Uploads.Enabled
}

func parseRetention(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return defaultUploadRetention, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, err
	}
	return d, nil
}

// MergeUploadPolicy combines a consumer slot (if any) with a file argument definition.
func MergeUploadPolicy(slot *UploadSlot, arg *Arg, defaultRetention string) (*FileUploadPolicy, error) {
	if arg == nil || arg.Type != "file" {
		return nil, errUpload("not a file field")
	}
	p := &FileUploadPolicy{
		MimeTypes:        append([]string{}, arg.MimeTypes...),
		Extensions:       append([]string{}, arg.Extensions...),
		MaxBytes:         arg.MaxBytes,
		MaxFilesPerActor: arg.MaxFilesPerActor,
		AllowInternal:    arg.AllowInternal,
		AllowExternal:    arg.AllowExternal,
		AllowAnonymous:   arg.AllowAnonymous,
		RequireLinkToken: arg.RequireLinkToken,
	}
	ret := strings.TrimSpace(defaultRetention)
	if slot != nil {
		if len(slot.MimeTypes) > 0 {
			p.MimeTypes = append([]string{}, slot.MimeTypes...)
		}
		if len(slot.Extensions) > 0 {
			p.Extensions = append([]string{}, slot.Extensions...)
		}
		if slot.MaxBytes > 0 {
			p.MaxBytes = slot.MaxBytes
		}
		if slot.MaxFilesPerActor > 0 {
			p.MaxFilesPerActor = slot.MaxFilesPerActor
		}
		if slot.AllowInternal {
			p.AllowInternal = true
		}
		if slot.AllowExternal {
			p.AllowExternal = true
		}
		if slot.AllowAnonymous {
			p.AllowAnonymous = true
		}
		if slot.RequireLinkToken {
			p.RequireLinkToken = true
		}
		if strings.TrimSpace(slot.Retention) != "" {
			ret = slot.Retention
		}
	}
	if arg.Retention != "" {
		ret = arg.Retention
	}
	d, err := parseRetention(ret)
	if err != nil {
		return nil, errUpload("invalid retention")
	}
	p.Retention = d
	if len(p.MimeTypes) == 0 || p.MaxBytes <= 0 {
		return nil, errUpload("mime_types and max_bytes are required")
	}
	if !p.AllowInternal && !p.AllowExternal && !p.AllowAnonymous {
		return nil, errUpload("at least one of allow_internal, allow_external, or allow_anonymous is required")
	}
	if p.MaxFilesPerActor <= 0 {
		p.MaxFilesPerActor = 100
	}
	return p, nil
}

type uploadErr string

func (e uploadErr) Error() string { return string(e) }

func errUpload(msg string) error { return uploadErr(msg) }

// SlotForField finds an upload slot on the consumer manifest.
func (m *Manifest) SlotForField(actionRef, field string) *UploadSlot {
	if m == nil || m.Uploads == nil || len(m.Uploads.Slots) == 0 {
		return nil
	}
	if s := m.Uploads.Slots[field]; s != nil {
		return s
	}
	if actionRef != "" {
		if s := m.Uploads.Slots[actionRef+"."+field]; s != nil {
			return s
		}
	}
	return nil
}
