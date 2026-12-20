package storage

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
)

func TestTenantRetirementInventory(t *testing.T) {
	tables := TenantDataTables()
	slices.Sort(tables)
	for _, dialect := range []string{"postgres", "mysql"} {
		files, err := filepath.Glob("../../migrations/" + dialect + "/*.sql")
		if err != nil {
			t.Fatal(err)
		}
		var expected []string
		for _, file := range files {
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range regexp.MustCompile("(?i)CREATE TABLE (?:IF NOT EXISTS )?([a-z0-9_]+)").FindAllStringSubmatch(string(raw), -1) {
				if m[1] != "processing_controls" {
					expected = append(expected, m[1])
				}
			}
		}
		slices.Sort(expected)
		if !slices.Equal(expected, tables) {
			t.Fatalf("review %s inventory %v vs %v", dialect, expected, tables)
		}
	}
}
