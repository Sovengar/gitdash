package gitstatus

import (
	"fmt"
	"strings"
	"testing"
)

// Why these three and not the whole package: they are the parsers that run once
// per repo on every refresh, so they are the only place where a per-line cost
// multiplies by the number of repos the dashboard paints. The perf stage
// (`.github/workflows/perf.yml`) puts a budget on their allocations.

// benchmarkPorcelain is a dirty tree with `n` entries, the shape the dashboard
// parses on a tick: four header lines plus the changed paths git reports.
func benchmarkPorcelain(n int) string {
	var b strings.Builder
	b.WriteString("# branch.oid 3f4e0c0f6a4e3c5a5d5b5e5a5d5b5e5a5d5b5e5a\n")
	b.WriteString("# branch.head feature/perf\n")
	b.WriteString("# branch.upstream origin/feature/perf\n")
	b.WriteString("# branch.ab +3 -1\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "1 .M N... 100644 100644 100644 %040d %040d internal/pkg/file%03d.go\n", i, i, i)
	}
	return b.String()
}

func BenchmarkParsePorcelain(b *testing.B) {
	in := benchmarkPorcelain(50)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st, files := ParsePorcelain(in)
		if len(files) != 50 || st.Branch != "feature/perf" {
			b.Fatalf("unexpected parse result: %d files, branch %q", len(files), st.Branch)
		}
	}
}

func BenchmarkParseLog(b *testing.B) {
	var sb strings.Builder
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&sb, "%040d\x00%d\x00subject %d\n", i, 1700000000+i, i)
	}
	in := sb.String()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := ParseLog(in); len(got) != 30 {
			b.Fatalf("parsed %d commits", len(got))
		}
	}
}

func BenchmarkParseRefs(b *testing.B) {
	var sb strings.Builder
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&sb, "refs/heads/branch-%02d\n", i)
	}
	sb.WriteString("refs/remotes/origin/HEAD\n")
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&sb, "refs/remotes/origin/branch-%02d\n", i)
	}
	in := sb.String()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if got := ParseRefs(in); len(got) != 80 {
			b.Fatalf("parsed %d refs", len(got))
		}
	}
}
