package access

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	harnessv1 "github.com/mirceanton/a2a-harness/backend/gen/harness/v1"
	"github.com/mirceanton/a2a-harness/backend/internal/app"
	"github.com/mirceanton/a2a-harness/backend/internal/database"
)

func testDeps(mode string) app.Deps {
	// The registry only takes the pool's Ping method value; no connection is
	// made in these tests.
	return app.Deps{
		DB:     &database.Database{Pool: &pgxpool.Pool{}},
		Logger: slog.Default(),
		Mode:   mode,
	}
}

func TestModuleNameAndWorkerNoop(t *testing.T) {
	m := Module{}
	if m.Name() != "access" {
		t.Fatalf("name = %q", m.Name())
	}
	d := testDeps("worker")
	r := app.NewRegistry(d)
	if err := m.Register(context.Background(), d, r); err != nil {
		t.Fatalf("worker Register: %v", err)
	}
}

// TestRegisterAccessWiring exercises the one-line wiring T05/T33 will use:
// RegisterAccess returns the Service the ProfileService handler delegates to.
func TestRegisterAccessWiring(t *testing.T) {
	d := testDeps("api")
	r := app.NewRegistry(d)
	svc, err := RegisterAccess(context.Background(), d, r,
		identityFor([]string{"model.example-model"}), testCatalog(),
		WithPolicyReader(testReader(t)))
	if err != nil {
		t.Fatalf("RegisterAccess: %v", err)
	}
	if err := svc.Readiness(context.Background()); err != nil {
		t.Fatalf("readiness: %v", err)
	}
	resp, err := svc.ListAccess(context.Background(), &harnessv1.ListAccessRequest{})
	if err != nil {
		t.Fatalf("ListAccess: %v", err)
	}
	found := false
	for _, e := range resp.GetEntries() {
		if e.GetKind() == harnessv1.AccessKind_ACCESS_KIND_MODEL && e.GetId() == "example-model" {
			found = true
		}
	}
	if !found {
		t.Fatal("example-model grant missing after wiring")
	}
}

func TestNewServiceRequiresIdentityAndReader(t *testing.T) {
	if _, err := NewService(testReader(t), nil); err == nil {
		t.Fatal("nil identity must be rejected")
	}
	if _, err := NewService(nil, identityFor(nil)); err == nil {
		t.Fatal("nil reader must be rejected")
	}
}
