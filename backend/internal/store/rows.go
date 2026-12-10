package store

import (
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// RowToJSONMap is pgx.RowToMap with values converted to their JSON form.
// pgx decodes uuid columns into [16]byte when the destination is "any",
// which encoding/json would emit as an array of numbers; they become
// canonical UUID strings instead. Use it for every map-shaped API response.
func RowToJSONMap(row pgx.CollectableRow) (map[string]any, error) {
	m, err := pgx.RowToMap(row)
	if err != nil {
		return nil, err
	}
	for k, v := range m {
		if b, ok := v.([16]byte); ok {
			m[k] = uuid.UUID(b).String()
		}
	}
	return m, nil
}
