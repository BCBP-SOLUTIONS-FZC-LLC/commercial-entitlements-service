package http

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// A small spec that takes the renderer branches the embedded spec doesn't:
// a message with no title or event type, long descriptions, an array of
// $ref items and a schema without property order.
const branchSpec = `
asyncapi: 3.0.0
info:
  title: Branches
  version: 0.0.1
servers:
  prod:
    host: sns.example
    protocol: sns
    description: "` + "LONGDESC" + `"
components:
  messages:
    Untitled:
      payload:
        $ref: '#/components/schemas/Payload'
  schemas:
    Item:
      type: object
      properties:
        id:
          type: string
    Payload:
      type: object
      required: [items]
      properties:
        note:
          type: string
          description: "` + "LONGDESC" + `"
        items:
          type: array
          items:
            $ref: '#/components/schemas/Item'
        tags:
          type: array
          items:
            type: string
        at:
          type: string
          format: date-time
`

func branchSpecYAML() []byte {
	return []byte(strings.ReplaceAll(branchSpec, "LONGDESC", strings.Repeat("x", 250)))
}

func TestRenderPage_BranchSpec(t *testing.T) {
	spec, err := readAsyncSpec(branchSpecYAML())
	require.NoError(t, err)

	for env, color := range map[string]string{"": "DEV", "staging": "#f59e0b", "prod": "#ec4b3c"} {
		var buf bytes.Buffer
		renderPage(&buf, spec, env)
		page := buf.String()
		assert.Contains(t, page, color, env)
		assert.Contains(t, page, "Untitled", "a message with no title is shown by name")
		assert.Contains(t, page, "…", "long descriptions are cut")
	}
}

func TestRenderServersSection_Empty(t *testing.T) {
	var buf bytes.Buffer
	renderServersSection(&buf, nil)
	renderServersSection(&buf, &yaml.Node{})
	assert.Empty(t, buf.String())
}

func TestAsyncPropType(t *testing.T) {
	assert.Equal(t, "Item", asyncPropType(&asyncProp{Ref: "#/components/schemas/Item"}))
	assert.Equal(t, "string(date-time)", asyncPropType(&asyncProp{Type: "string", Format: "date-time"}))
	assert.Equal(t, "array<string>", asyncPropType(&asyncProp{Type: "array", Items: &asyncProp{Type: "string"}}))
	assert.Equal(t, "array<Item>", asyncPropType(&asyncProp{Type: "array", Items: &asyncProp{Ref: "#/components/schemas/Item"}}))
}

func TestAsyncSchema_UnmarshalError(t *testing.T) {
	var s asyncSchema
	err := yaml.Unmarshal([]byte("required: {not: a-list}\n"), &s)
	assert.Error(t, err)
}

func TestRenderPropsTable_NoPropertyOrder(t *testing.T) {
	var buf bytes.Buffer
	renderPropsTable(&buf, &asyncSchema{
		Required:   []string{"b"},
		Properties: map[string]asyncProp{"a": {Type: "string"}, "b": {Type: "integer"}},
	}, "S")
	out := buf.String()
	assert.Less(t, strings.Index(out, ">b<"), strings.Index(out, ">a<"), "required properties first")
}
