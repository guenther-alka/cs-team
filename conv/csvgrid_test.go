package conv

import "testing"

func TestToCSVHugeGrid(t *testing.T) {
	b := ToCSV(map[string]string{"A1": "x", "ZZ99999": "y"})
	if len(b) > 2<<20 {
		t.Fatalf("CSV zu gross: %d Byte", len(b))
	}
	if s := string(ToCSV(map[string]string{"A1": "a", "C2": "c"})); s != "a,,\n,,c\n" {
		t.Fatalf("kleines Gitter: %q", s)
	}
}
