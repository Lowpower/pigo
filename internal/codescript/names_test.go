package codescript

import "testing"

func TestLooseAndComparableNames(t *testing.T) {
	if looseName("GitHub") != "github" || looseName("mcp__github") != "github" {
		t.Fatal(looseName("GitHub"), looseName("mcp__github"))
	}
	if looseName("github.get_me") != "github__get_me" || looseName("Notes/list") != "notes__list" {
		t.Fatal(looseName("github.get_me"), looseName("Notes/list"))
	}
	if comparableName("Delete-File") != "deletefile" || comparableName("deleteFile") != "deletefile" {
		t.Fatal(comparableName("Delete-File"))
	}
}

func TestFindToolNamedUnique(t *testing.T) {
	tools := []Tool{{Name: "bash"}, {Name: "read"}}
	got, ok := findToolNamed(tools, "Bash")
	if !ok || got.Name != "bash" {
		t.Fatalf("%v %v", got, ok)
	}
	if _, ok := findToolNamed([]Tool{{Name: "deleteFile"}, {Name: "delete_file"}}, "deletefile"); ok {
		t.Fatal("ambiguous match")
	}
}
