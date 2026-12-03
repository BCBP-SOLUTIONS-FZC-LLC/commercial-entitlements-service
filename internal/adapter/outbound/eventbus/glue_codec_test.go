package eventbus

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	awscredentials "github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/events"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

// The codec itself (version resolution, Glue framing, fail-fast) is
// platform-events' events.GlueCodec; these tests cover what this package
// supplies (definitions, the Glue client adapter) and the codec built from it.

// ── asciiEscape ───────────────────────────────────────────────────────────

func TestAsciiEscape_PureASCII_Unchanged(t *testing.T) {
	input := `{"type":"object","title":"TestSchema"}`
	result := asciiEscape([]byte(input))
	assert.Equal(t, input, result)
}

func TestAsciiEscape_NonASCIIChar_EscapedWithUnicode(t *testing.T) {
	// 'é' is U+00E9 — fits in BMP. asciiEscape must produce the \uXXXX form.
	input := []byte("caf\xc3\xa9") // UTF-8 encoding of "café"
	result := asciiEscape(input)
	// asciiEscape outputs the literal characters \, u, 0, 0, e, 9.
	assert.Equal(t, "caf\\u00e9", result, "BMP character must be \\uXXXX escaped")
}

func TestAsciiEscape_SurrogatePair_EscapedAsPair(t *testing.T) {
	// U+1F600 (😀) is above U+FFFF and must be encoded as a surrogate pair.
	input := []byte("\xf0\x9f\x98\x80") // UTF-8 for U+1F600
	result := asciiEscape(input)
	// Expect two \uXXXX escapes (surrogate pair).
	count := 0
	for i := 0; i < len(result)-5; i++ {
		if result[i] == '\\' && result[i+1] == 'u' {
			count++
		}
	}
	assert.Equal(t, 2, count, "code point above U+FFFF must produce two \\uXXXX escape sequences")
}

func TestAsciiEscape_Empty_ReturnsEmpty(t *testing.T) {
	assert.Equal(t, "", asciiEscape([]byte{}))
}

// ── AllSchemaNames ────────────────────────────────────────────────────────

func TestAllSchemaNames_ReturnsNonEmpty(t *testing.T) {
	names, err := AllSchemaNames()
	require.NoError(t, err)
	assert.NotEmpty(t, names, "at least one produced-event schema must be embedded")
}

func TestAllSchemaNames_NamesAreNonEmpty(t *testing.T) {
	names, err := AllSchemaNames()
	require.NoError(t, err)
	for _, name := range names {
		assert.NotEmpty(t, name, "schema name must not be an empty string")
	}
}

func TestAllSchemaNames_Containstenant_entitlements_changed(t *testing.T) {
	names, err := AllSchemaNames()
	require.NoError(t, err)
	found := false
	for _, n := range names {
		if n == "tenant_entitlements_changed" {
			found = true
			break
		}
	}
	assert.True(t, found, "tenant_entitlements_changed must be listed as a produced-event schema")
}

// ── registeredDefinition (embedded FS) ───────────────────────────────────

func TestRegisteredDefinition_KnownSchema_ReturnsNonEmpty(t *testing.T) {
	def, err := registeredDefinition(schemasRaw, "tenant_entitlements_changed")
	require.NoError(t, err)
	assert.NotEmpty(t, def)
}

func TestRegisteredDefinition_UnknownSchema_ReturnsError(t *testing.T) {
	_, err := registeredDefinition(schemasRaw, "NonExistentSchemaXYZ")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no embedded schema file")
}

func TestRegisteredDefinition_ResultIsASCII(t *testing.T) {
	def, err := registeredDefinition(schemasRaw, "tenant_entitlements_changed")
	require.NoError(t, err)
	for _, b := range []byte(def) {
		assert.Less(t, int(b), 128, fmt.Sprintf("definition must be pure ASCII; got byte %d", b))
	}
}

// ── eventTypeFromSchemaFile — unmapped filename ───────────────────────────

func TestEventTypeFromSchemaFile_MappedFilename_ReturnsConstant(t *testing.T) {
	name := eventTypeFromSchemaFile("tenant_entitlements_changed.json")
	assert.Equal(t, domain.EventTypeTenantEntitlementsChanged, name)
}

func TestEventTypeFromSchemaFile_UnmappedFilename_StripsExtension(t *testing.T) {
	// Filename not in schemaFileNames map → falls through to TrimSuffix path.
	name := eventTypeFromSchemaFile("some_future_event.json")
	assert.Equal(t, "some_future_event", name)
}

func TestEventTypeFromSchemaFile_NoExtension_ReturnsAsIs(t *testing.T) {
	name := eventTypeFromSchemaFile("no_extension")
	assert.Equal(t, "no_extension", name)
}

// ── NewGlueCodec — fake Glue API server ───────────────────────────────────
//
// The tests below start a minimal httptest server that responds to
// AWSGlue.GetSchemaByDefinition and verify that NewGlueCodec and its
// helpers exercise the success and error branches.

func TestNewGlueCodec_FakeServer_Success(t *testing.T) {
	versionID := uuid.New().String()
	client := startFakeGlueServer(t, 200,
		`{"SchemaVersionId":"`+versionID+`","Status":"AVAILABLE"}`)

	codec, err := NewGlueCodec(context.Background(), client, "test-registry",
		[]string{domain.EventTypeTenantEntitlementsChanged})
	require.NoError(t, err)
	assert.NotNil(t, codec)
}

func TestNewGlueCodec_FakeServer_NilSchemaVersionId_ReturnsError(t *testing.T) {
	client := startFakeGlueServer(t, 200, `{"Status":"AVAILABLE"}`)
	_, err := NewGlueCodec(context.Background(), client, "test-registry",
		[]string{domain.EventTypeTenantEntitlementsChanged})
	require.Error(t, err, "nil SchemaVersionId must cause NewGlueCodec to fail")
}

func TestNewGlueCodec_FakeServer_StatusNotAvailable_ReturnsError(t *testing.T) {
	versionID := uuid.New().String()
	client := startFakeGlueServer(t, 200,
		`{"SchemaVersionId":"`+versionID+`","Status":"PENDING"}`)
	_, err := NewGlueCodec(context.Background(), client, "test-registry",
		[]string{domain.EventTypeTenantEntitlementsChanged})
	require.Error(t, err, "non-AVAILABLE schema status must cause NewGlueCodec to fail")
}

func TestNewGlueCodec_FakeServer_APIError_ReturnsError(t *testing.T) {
	client := startFakeGlueServer(t, 500,
		`{"__type":"InternalServiceException","Message":"internal error"}`)
	_, err := NewGlueCodec(context.Background(), client, "test-registry",
		[]string{domain.EventTypeTenantEntitlementsChanged})
	require.Error(t, err, "Glue API error must cause NewGlueCodec to fail")
}

// startFakeGlueServer starts an httptest.Server that returns the given HTTP
// status code and JSON body for every request, then wires a *glue.Client
// pointed at that server with static credentials so no real AWS call is made.
func startFakeGlueServer(t *testing.T, statusCode int, responseBody string) *glue.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-amz-json-1.1")
		w.WriteHeader(statusCode)
		_, _ = w.Write([]byte(responseBody))
	}))
	t.Cleanup(srv.Close)

	cfg, err := awsconfig.LoadDefaultConfig(context.Background(),
		awsconfig.WithRegion("us-east-1"),
		awsconfig.WithCredentialsProvider(
			awscredentials.NewStaticCredentialsProvider("AKID", "SECRET", "TOKEN"),
		),
	)
	require.NoError(t, err)

	ep := srv.URL
	return glue.NewFromConfig(cfg, func(o *glue.Options) {
		o.BaseEndpoint = &ep
	})
}

// The codec built by NewGlueCodec stamps the version the registry returned for
// this binary's definition and frames the payload in the Glue wire format,
// which platform-events' GlueDecodeCodec reads back.
func TestNewGlueCodec_FakeServer_EncodeStampsVersionAndFrames(t *testing.T) {
	versionID := uuid.New().String()
	client := startFakeGlueServer(t, 200, `{"SchemaVersionId":"`+versionID+`","Status":"AVAILABLE"}`)
	codec, err := NewGlueCodec(context.Background(), client, "test-registry",
		[]string{domain.EventTypeTenantEntitlementsChanged})
	require.NoError(t, err)

	payload := json.RawMessage(`{"tenant_id":"` + uuid.New().String() + `","version":1}`)
	out, vid, err := codec.Encode(context.Background(), domain.EventTypeTenantEntitlementsChanged, payload)
	require.NoError(t, err)
	assert.Equal(t, versionID, vid)
	assert.Equal(t, byte(0x03), out[0], "Glue header version byte")

	back, err := events.GlueDecodeCodec{}.Decode(context.Background(), domain.EventTypeTenantEntitlementsChanged, out)
	require.NoError(t, err)
	assert.JSONEq(t, string(payload), string(back))

	_, _, err = codec.Encode(context.Background(), "not_configured", payload)
	assert.ErrorIs(t, err, events.ErrGlueNoSchema, "an event type it was not built for is refused")
}

func TestNewGlueCodec_UnknownSchemaName_FailsBeforeCallingGlue(t *testing.T) {
	_, err := NewGlueCodec(context.Background(), nil, "test-registry", []string{"NonExistentSchemaXYZ"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no embedded schema file")
}
