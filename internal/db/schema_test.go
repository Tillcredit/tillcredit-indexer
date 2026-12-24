package db

import "testing"

func TestSchemaForIsStablePerDeployment(t *testing.T) {
	a := SchemaFor([]string{"C1", "C2", "C3"})
	if a != SchemaFor([]string{"C1", "C2", "C3"}) {
		t.Fatal("same contracts must reuse their schema")
	}
	if a == SchemaFor([]string{"C1", "C2", "C4"}) {
		t.Fatal("a new deployment must get its own schema")
	}
}
