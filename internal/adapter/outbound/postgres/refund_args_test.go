package postgres

// D-034: SumByAddon under PgBouncer mode. pgcommon sets
// DefaultQueryExecMode = QueryExecModeSimpleProtocol when PGBouncerMode is on
// (pgcommon pool.go), and in that mode pgx encodes every query argument
// client-side with pgtype.Map.Encode(oid 0, text format) (pgx values.go
// convertSimpleArgument). An argument that cannot be encoded that way fails
// before the statement reaches Postgres — so Postgres logs nothing.

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/require"
)

// encodeSimpleProtocol mirrors pgx's convertSimpleArgument (pgx v5 values.go).
func encodeSimpleProtocol(arg any) (string, error) {
	buf, err := pgtype.NewMap().Encode(0, pgtype.TextFormatCode, arg, nil)
	if err != nil {
		return "", err
	}
	return string(buf), nil
}

func TestSumByAddonArgs_EncodableInSimpleProtocol(t *testing.T) {
	a1, a2 := uuid.New(), uuid.New()
	args := sumByAddonArgs(uuid.New(), []uuid.UUID{a1, a2})
	texts := make([]string, len(args))
	for i, a := range args {
		text, err := encodeSimpleProtocol(a)
		require.NoError(t, err, "argument $%d (%T) cannot be encoded for the simple protocol", i+1, a)
		require.NotEmpty(t, text)
		texts[i] = text
	}
	// $2 must be an array literal holding both ids, for the $2::uuid[] cast.
	require.Len(t, texts, 2)
	require.True(t, strings.HasPrefix(texts[1], "{") && strings.HasSuffix(texts[1], "}"), texts[1])
	require.Contains(t, texts[1], a1.String())
	require.Contains(t, texts[1], a2.String())
	require.Contains(t, sumByAddonSQL, "ANY($2::uuid[])")
}
