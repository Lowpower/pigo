package tools

import "testing"

func TestCompileToolGlobs(t *testing.T) {
	cases := []struct {
		name    string
		find    bool
		pattern string
		path    string
		want    bool
	}{
		{name: "find star go top", find: true, pattern: "*.go", path: "a.go", want: true},
		{name: "find star go nested", find: true, pattern: "*.go", path: "sub/c.go", want: true},
		{name: "grep star go nested", find: false, pattern: "*.go", path: "sub/c.go", want: true},
		{name: "find star go rejects txt", find: true, pattern: "*.go", path: "sub/c.txt", want: false},

		{name: "find doublestar go", find: true, pattern: "**/*.go", path: "src/pkg/a.go", want: true},
		{name: "grep doublestar go", find: false, pattern: "**/*.go", path: "src/pkg/a.go", want: true},

		{name: "find src spec at root", find: true, pattern: "src/**/*.spec.ts", path: "src/a.spec.ts", want: true},
		{name: "find src spec deeper", find: true, pattern: "src/**/*.spec.ts", path: "x/src/a.spec.ts", want: true},
		{name: "find src spec rejects other", find: true, pattern: "src/**/*.spec.ts", path: "src/a.ts", want: false},
		{name: "grep src spec at root", find: false, pattern: "src/**/*.spec.ts", path: "src/a.spec.ts", want: true},
		{name: "grep src spec not deeper", find: false, pattern: "src/**/*.spec.ts", path: "x/src/a.spec.ts", want: false},

		{name: "find src star go", find: true, pattern: "src/*.go", path: "src/a.go", want: true},
		{name: "find src star go any src", find: true, pattern: "src/*.go", path: "lib/src/a.go", want: true},
		{name: "find src star go not nested file", find: true, pattern: "src/*.go", path: "src/sub/a.go", want: false},

		{name: "find anchored slash", find: true, pattern: "/src/*.go", path: "src/a.go", want: true},
		{name: "find anchored slash not deeper", find: true, pattern: "/src/*.go", path: "x/src/a.go", want: false},
		{name: "find anchored top", find: true, pattern: "/*.go", path: "a.go", want: true},
		{name: "find anchored top not nested", find: true, pattern: "/*.go", path: "sub/a.go", want: false},
		{name: "grep anchored slash", find: false, pattern: "/src/*.go", path: "src/a.go", want: true},
		{name: "grep anchored slash not deeper", find: false, pattern: "/src/*.go", path: "x/src/a.go", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			compile := compileGrepGlob
			if tc.find {
				compile = compileFindGlob
			}
			g, err := compile(tc.pattern)
			if err != nil {
				t.Fatalf("compile %q: %v", tc.pattern, err)
			}
			if got := g.Match(tc.path); got != tc.want {
				t.Fatalf("Match(%q) = %v, want %v", tc.path, got, tc.want)
			}
		})
	}
}
