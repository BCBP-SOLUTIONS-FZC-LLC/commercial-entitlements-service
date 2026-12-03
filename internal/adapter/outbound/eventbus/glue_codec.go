package eventbus

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	gluetypes "github.com/aws/aws-sdk-go-v2/service/glue/types"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/events"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

// The Glue Schema Registry codec is platform-events' events.GlueCodec: it
// resolves each produced event's schema version once at startup, by
// definition, frames payloads in the Glue wire format and fails fast on an
// unregistered or non-AVAILABLE version. This file only supplies what is this
// service's: the schema definitions it validates against (embedded
// schemas/*.json, normalised the way schema-gov registers them) and the AWS
// Glue client lookup, which platform-events leaves to the service (it has no
// AWS SDK dependency).

// NewGlueCodec builds platform-events' Glue codec for the given produced
// event types, resolving each one's version in registryName from this
// binary's own schema definition — never merely the registry's latest.
func NewGlueCodec(ctx context.Context, client *glue.Client, registryName string, schemaNames []string) (*events.GlueCodec, error) {
	defs := make(map[string]string, len(schemaNames))
	for _, name := range schemaNames {
		def, err := registeredDefinition(schemasRaw, name)
		if err != nil {
			return nil, fmt.Errorf("glue codec: schema %q: %w", name, err)
		}
		defs[name] = def
	}
	codec, err := events.NewGlueCodec(ctx, GlueRegistry{Client: client}, events.GlueCodecConfig{Registry: registryName, Schemas: defs})
	if err != nil {
		return nil, fmt.Errorf("%w — register it via `make schema-register` or wait for schema-registry.yml", err)
	}
	return codec, nil
}

// GlueRegistry adapts the AWS Glue client to events.GlueClient, the registry
// lookup platform-events' codec needs (glue:GetSchemaByDefinition).
type GlueRegistry struct{ Client *glue.Client }

var _ events.GlueClient = GlueRegistry{}

// SchemaVersionByDefinition returns the registry's version for definition.
func (g GlueRegistry) SchemaVersionByDefinition(ctx context.Context, registryName, schemaName, definition string) (events.GlueSchemaVersion, error) {
	out, err := g.Client.GetSchemaByDefinition(ctx, &glue.GetSchemaByDefinitionInput{
		SchemaId:         &gluetypes.SchemaId{RegistryName: &registryName, SchemaName: &schemaName},
		SchemaDefinition: &definition,
	})
	if err != nil {
		return events.GlueSchemaVersion{}, err
	}
	return events.GlueSchemaVersion{ID: aws.ToString(out.SchemaVersionId), Status: string(out.Status)}, nil
}

func registeredDefinition(fsys fs.FS, schemaName string) (string, error) {
	entries, err := fs.ReadDir(fsys, "schemas")
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		if eventTypeFromSchemaFile(e.Name()) != schemaName {
			continue
		}
		raw, err := fs.ReadFile(fsys, path.Join("schemas", e.Name()))
		if err != nil {
			return "", fmt.Errorf("read embedded schema %s: %w", e.Name(), err)
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, raw); err != nil {
			return "", fmt.Errorf("compact schema %s: %w", e.Name(), err)
		}
		return asciiEscape(compact.Bytes()), nil
	}
	return "", fmt.Errorf("no embedded schema file for %q", schemaName)
}

func asciiEscape(b []byte) string {
	var out strings.Builder
	out.Grow(len(b))
	for len(b) > 0 {
		r, size := utf8.DecodeRune(b)
		b = b[size:]
		switch {
		case r < utf8.RuneSelf:
			out.WriteRune(r)
		case r > 0xFFFF:
			r -= 0x10000
			fmt.Fprintf(&out, "\\u%04x\\u%04x", 0xD800+(r>>10), 0xDC00+(r&0x3FF))
		default:
			fmt.Fprintf(&out, "\\u%04x", r)
		}
	}
	return out.String()
}

// AllSchemaNames returns the event-type names for every produced event schema
// embedded under schemas/.
func AllSchemaNames() ([]string, error) {
	entries, err := fs.ReadDir(schemasRaw, "schemas")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		name := eventTypeFromSchemaFile(e.Name())
		if domain.IsProducedEvent(name) {
			out = append(out, name)
		}
	}
	return out, nil
}

// schemaFileNames maps every embedded schemas/*.json filename to its event type.
var schemaFileNames = map[string]string{
	"tenant_entitlements_changed.json": domain.EventTypeTenantEntitlementsChanged,
}

func eventTypeFromSchemaFile(filename string) string {
	if name, ok := schemaFileNames[filename]; ok {
		return name
	}
	return strings.TrimSuffix(filename, ".json")
}
