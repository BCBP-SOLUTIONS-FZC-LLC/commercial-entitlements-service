package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swaggo/swag"

	_ "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/docs/swagger"
)

// The served document (docs.go's template, rendered by swag) is valid JSON and
// uses platform-gincommon's shared Problem Details contract, not definitions
// generated from gincommon's internal types.
func TestServedDocUsesSharedProblemContract(t *testing.T) {
	doc, err := swag.ReadDoc("swagger")
	require.NoError(t, err)
	require.True(t, json.Valid([]byte(doc)), "served swagger is not valid JSON")
	assert.Contains(t, doc, `"#/responses/NotFound"`)
	assert.Contains(t, doc, `"ProblemDetails"`)
	assert.NotContains(t, doc, "platform-gincommon_v2_internal")
}

func TestMerge_PointsErrorsAtSharedContract(t *testing.T) {
	doc := map[string]any{
		"definitions": map[string]any{
			"github_com_BCBP-SOLUTIONS-FZC-LLC_platform-gincommon_v2_pkg_problem.Problem": map[string]any{},
			"http.OverrideResponse": map[string]any{},
		},
		"paths": map[string]any{"/x": map[string]any{"get": map[string]any{"responses": map[string]any{
			"200": map[string]any{"description": "OK"},
			"404": map[string]any{"description": "Not Found"},
			"503": map[string]any{"description": "Not ready"},
		}}}},
	}
	require.NoError(t, merge(doc))

	defs := doc["definitions"].(map[string]any)
	assert.Contains(t, defs, "ProblemDetails")
	assert.Contains(t, defs, "ValidationError")
	assert.Contains(t, defs, "http.OverrideResponse")
	for name := range defs {
		assert.False(t, strings.Contains(name, "platform-gincommon"), name)
	}
	rs := doc["paths"].(map[string]any)["/x"].(map[string]any)["get"].(map[string]any)["responses"].(map[string]any)
	assert.Equal(t, map[string]any{"description": "OK"}, rs["200"])
	assert.Equal(t, map[string]any{"$ref": "#/responses/NotFound"}, rs["404"])
	assert.Equal(t, "#/definitions/ProblemDetails", rs["503"].(map[string]any)["schema"].(map[string]any)["$ref"])
	assert.Contains(t, doc["responses"], "InternalServerError")
}
