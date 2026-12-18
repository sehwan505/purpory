package project

import "testing"

func TestRequestedIDAndValidateID(t *testing.T) {
	t.Setenv("PURPORY_PROJECT_ID", "from-env")
	if got := RequestedID(" explicit "); got != "explicit" {
		t.Fatalf("explicit ID not used: %q", got)
	}
	if got := RequestedID(""); got != "from-env" {
		t.Fatalf("environment ID not used: %q", got)
	}
	if got, err := ValidateID(" demo "); err != nil || got != "demo" {
		t.Fatalf("valid ID rejected: %q %v", got, err)
	}
	if _, err := ValidateID("bad id"); err == nil {
		t.Fatal("whitespace ID accepted")
	}
}
