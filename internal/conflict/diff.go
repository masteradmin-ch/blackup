package conflict

import (
	"strconv"
	"strings"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// maxEditDistance bounds the Myers search (and with it its memory, about
// maxEditDistance^2 ints). Beyond it the changed middle part is reported as
// one block of deleted and added lines, which is correct but not minimal.
const maxEditDistance = 1500

// The marker line diff -u writes after a line that has no final newline: Op is
// a backslash, so printing Op+Text gives "\ No newline at end of file".
const (
	noNewlineOp   = "\\"
	noNewlineText = " No newline at end of file"
)

// Diff returns a unified, line-based diff from a to b with the given number
// of context lines, as hunk header ("@") lines followed by " ", "-" and "+"
// lines. Identical inputs give no lines. Hunk headers follow diff -u: a count
// of 1 is written without ",n", an empty range starts at the line before.
// A last line without trailing newline is a different line from the same text
// with one; like diff -u, the line is followed by a "\\" line with the text
// " No newline at end of file". Hunk counts do not include marker lines.
func Diff(a, b []byte, context int) []model.DiffLine {
	return hunks(editScript(splitLines(a), splitLines(b)), max(context, 0))
}

// splitLines splits into lines that keep their "\n", so that a missing final
// newline makes the last line unequal to its terminated twin.
func splitLines(s []byte) []string {
	lines := strings.SplitAfter(string(s), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// edit is one step of the script: ' ' (both), '-' (only in a), '+' (only in b).
type edit struct {
	op   byte
	text string
}

func editScript(a, b []string) []edit {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	ma, mb := a[pre:len(a)-suf], b[pre:len(b)-suf]
	var out []edit
	for _, l := range a[:pre] {
		out = append(out, edit{' ', l})
	}
	for _, op := range myers(ma, mb) {
		switch op {
		case ' ':
			out = append(out, edit{' ', ma[0]})
			ma, mb = ma[1:], mb[1:]
		case '-':
			out = append(out, edit{'-', ma[0]})
			ma = ma[1:]
		default:
			out = append(out, edit{'+', mb[0]})
			mb = mb[1:]
		}
	}
	for _, l := range a[len(a)-suf:] {
		out = append(out, edit{' ', l})
	}
	return out
}

// myers returns the operations (' ', '-', '+') turning a into b, using the
// greedy forward algorithm with a trace for the backtrack.
func myers(a, b []string) []byte {
	n, m := len(a), len(b)
	if n == 0 || m == 0 {
		return append([]byte(strings.Repeat("-", n)), strings.Repeat("+", m)...)
	}
	limit := min(n+m, maxEditDistance)
	off := limit + 1
	v := make([]int, 2*limit+3)
	trace := make([][]int, 0, 16)
	for d := 0; d <= limit; d++ {
		for k := -d; k <= d; k += 2 {
			x := v[off+k+1]
			if k != -d && (k == d || v[off+k-1] >= v[off+k+1]) {
				x = v[off+k-1] + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x, y = x+1, y+1
			}
			v[off+k] = x
			if x >= n && y >= m {
				trace = append(trace, append([]int(nil), v[off-d:off+d+1]...))
				return backtrack(trace, n, m)
			}
		}
		trace = append(trace, append([]int(nil), v[off-d:off+d+1]...))
	}
	return append([]byte(strings.Repeat("-", n)), strings.Repeat("+", m)...)
}

func backtrack(trace [][]int, n, m int) []byte {
	var rev []byte
	x, y := n, m
	for d := len(trace) - 1; d > 0; d-- {
		prev := trace[d-1] // round d-1, index k+(d-1)
		at := func(k int) int { return prev[k+d-1] }
		k := x - y
		pk := k - 1
		if k == -d || (k != d && at(k-1) < at(k+1)) {
			pk = k + 1
		}
		px := at(pk)
		py := px - pk
		for x > px && y > py {
			rev = append(rev, ' ')
			x, y = x-1, y-1
		}
		if x == px {
			rev = append(rev, '+')
		} else {
			rev = append(rev, '-')
		}
		x, y = px, py
	}
	for x > 0 && y > 0 {
		rev = append(rev, ' ')
		x, y = x-1, y-1
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

// hunks groups the script into unified hunks. Changes at most 2*context equal
// lines apart share a hunk.
func hunks(es []edit, context int) []model.DiffLine {
	var out []model.DiffLine
	aLine, bLine := 1, 1 // 1-based line numbers of es[i]
	for i := 0; i < len(es); {
		if es[i].op == ' ' {
			i, aLine, bLine = i+1, aLine+1, bLine+1
			continue
		}
		// hunk start: up to context equal lines before es[i]
		start := i
		for start > 0 && i-start < context && es[start-1].op == ' ' {
			start--
		}
		ha, hb := aLine-(i-start), bLine-(i-start)
		end, lastChange := i, i
		for j := i; j < len(es); j++ {
			if es[j].op != ' ' {
				lastChange = j
			} else if j-lastChange > 2*context {
				break
			}
			end = j + 1
		}
		end = min(lastChange+1+context, end)
		var body []model.DiffLine
		na, nb := 0, 0
		for _, e := range es[start:end] {
			body = append(body, model.DiffLine{Op: string(e.op), Text: strings.TrimSuffix(e.text, "\n")})
			if !strings.HasSuffix(e.text, "\n") {
				body = append(body, model.DiffLine{Op: noNewlineOp, Text: noNewlineText})
			}
			if e.op != '+' {
				na++
			}
			if e.op != '-' {
				nb++
			}
		}
		out = append(out, model.DiffLine{Op: "@", Text: "@@ -" + rng(ha, na) + " +" + rng(hb, nb) + " @@"})
		out = append(out, body...)
		for _, e := range es[i:end] {
			if e.op != '+' {
				aLine++
			}
			if e.op != '-' {
				bLine++
			}
		}
		i = end
	}
	return out
}

// rng formats a hunk range like diff -u.
func rng(start, n int) string {
	switch n {
	case 1:
		return strconv.Itoa(start)
	case 0:
		return strconv.Itoa(start-1) + ",0"
	}
	return strconv.Itoa(start) + "," + strconv.Itoa(n)
}
