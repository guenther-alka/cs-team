package files

import (
	"context"
	"testing"

	"cs-team/store"
)

// cachePut: nach einem Schreibzugriff stimmt der Zwischenspeicher ohne Neuladen (kein O(N^2) beim Massen-Upload).
type countStore struct {
	store.Store
	lists int
}

func (c *countStore) List(ctx context.Context, prefix string) ([]store.Info, error) {
	c.lists++
	return c.Store.List(ctx, prefix)
}

func TestCachePut(t *testing.T) {
	ctx := context.Background()
	cs := &countStore{Store: store.NewMem()}
	s := &Svc{St: cs, Max: 1 << 20}
	s.saveMeta(ctx, &Meta{Name: "a.txt", Owner: "bob", Size: 5})
	if u, _ := s.Usage(ctx, "bob"); u != 5 {
		t.Fatalf("usage %d", u)
	}
	n := cs.lists
	for _, x := range []string{"b.txt", "c.txt", "a.txt"} {
		s.saveMeta(ctx, &Meta{Name: x, Owner: "bob", Size: 10})
	}
	if u, _ := s.Usage(ctx, "bob"); u != 30 {
		t.Fatalf("usage nach cachePut %d", u)
	}
	if cs.lists != n {
		t.Fatalf("Metadaten neu geladen: %d List-Aufrufe", cs.lists-n)
	}
}
