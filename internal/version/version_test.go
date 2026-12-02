package version

import "testing"

func TestCurrentShortensBuildCommit(t *testing.T) {
	original := Commit
	t.Cleanup(func() { Commit = original })

	Commit = "0123456789abcdef0123456789abcdef01234567"
	if got := Current().Commit; got != "0123456" {
		t.Errorf("commit = %q, want %q", got, "0123456")
	}
}
