package catalogue

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/catalogue/cataloguetest"
	"github.com/masteradmin-ch/blackup/internal/syncname"
)

func mustEncode(t testing.TB, c *Catalogue) []byte {
	t.Helper()
	b, err := Encode(c)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// seal packs a body as Encode does, whatever is in it.
func seal(t testing.TB, head string, body []byte) []byte {
	t.Helper()
	raw := append([]byte(head), body...)
	sum := sha256.Sum256(raw)
	return zip(t, append(raw, sum[:]...))
}

func zip(t testing.TB, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, err := zw.Write(raw)
	if err := errors.Join(err, zw.Close()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func small() *Catalogue {
	l := &lists{}
	l.Add(file("f", 1, 0), folder("d", 0), link("l", "f"))
	l.Add(file("f", 2, 0))
	l.Add(file("f", 1, 0))
	return build(l)
}

func TestCodec(t *testing.T) {
	eachSeed(t, func(t *testing.T, l *lists) {
		delete(l.Items, l.Archives[3].Name)
		c := build(l)
		c.Drop(l.Archives[10].Name, l.Archives[39].Name)
		c.Reconcile(append(l.Without(10, 39).Archives, borg.Archive{Name: "between", Time: archive(20).Time.Add(time.Minute)}))
		c.Incomplete = true
		got, err := Decode(mustEncode(t, c))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, c) {
			t.Fatal("the catalogue changed on the way")
		}
	})
	t.Run("empty", func(t *testing.T) {
		got, err := Decode(mustEncode(t, &Catalogue{}))
		if err != nil || got.Revision() != (&Catalogue{}).Revision() {
			t.Fatalf("%+v %v", got, err)
		}
	})
	t.Run("any name", func(t *testing.T) {
		names := []string{"\n", "\xff\xfe", "\xed\xb3\xbf", "a\\b", " ", "~", strings.Repeat("d/", syncname.MaxLevels-1) + "x", strings.Repeat("n", syncname.MaxPath)}
		l := &lists{}
		for _, n := range names {
			l.Items = nil
			l.Archives = nil
			l.Add(file(n, 1<<62, 0), link("l", n))
			got, err := Decode(mustEncode(t, build(l)))
			if err != nil || len(got.Of(n)) != 1 || got.Of("l")[0].Target != n {
				t.Errorf("%.20q: %v", n, err)
			}
		}
	})
	t.Run("missing times", func(t *testing.T) {
		l := &lists{}
		l.Add(borg.Item{Path: "f", Type: "-"})
		got, err := Decode(mustEncode(t, build(l)))
		if err != nil || !got.Of("f")[0].Mtime.IsZero() {
			t.Fatal(err)
		}
	})
}

func TestDecodeDamaged(t *testing.T) {
	b := mustEncode(t, small())
	for i := range b {
		bad := bytes.Clone(b)
		bad[i] ^= 0xff
		if _, err := Decode(bad); !errors.Is(err, ErrCorrupt) {
			t.Errorf("byte %d flipped: %v", i, err)
		}
		if _, err := Decode(b[:i]); !errors.Is(err, ErrCorrupt) {
			t.Errorf("cut after %d bytes: %v", i, err)
		}
	}
	for name, bad := range map[string][]byte{
		"a byte": append(bytes.Clone(b), 0), "twice": append(bytes.Clone(b), b...), "nothing": nil, "text": []byte("no catalogue at all"),
		"foreign gzip": zip(t, []byte("hello")), "empty gzip": zip(t, nil),
		"checksum": zip(t, append(append([]byte(head), body(small(), true)...), make([]byte, sha256.Size)...)),
		"rest":     seal(t, head, append(body(small(), true), 0)),
	} {
		if _, err := Decode(bad); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestDecodeOtherFormat(t *testing.T) {
	for _, h := range []string{"blackup-catalogue 0\n", "blackup-catalogue 2\n", "blackup-catalogue 11\n"} {
		_, err := Decode(seal(t, h, []byte("whatever comes then")))
		if !errors.Is(err, ErrFormat) || errors.Is(err, ErrCorrupt) {
			t.Errorf("%q: %v", h, err)
		}
	}
	for _, h := range []string{"blackup-catalogue x\n", "blackup-catalogue 2", "other 1\n"} {
		if _, err := Decode(seal(t, h, nil)); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%q: %v", h, err)
		}
	}
}

// Every case is a well-formed, well-checksummed answer with one thing wrong.
func TestDecodeRefuses(t *testing.T) {
	cases := map[string]func(c *Catalogue){}
	for _, p := range []string{"", ".", "/abs", "../x", "a/../b", "a//b", "a/", "./a", ".stversions/x", ".stfolder"} {
		cases[fmt.Sprintf("path %q", p)] = func(c *Catalogue) { c.versions = c.versions[:1]; c.versions[0].Path = p }
	}
	for name, p := range tooLong {
		cases["path: "+name] = func(c *Catalogue) { c.versions = c.versions[:1]; c.versions[0].Path = p }
	}
	cases["long target"] = func(c *Catalogue) { c.versions[3].Target = strings.Repeat("n", 4097) }
	cases["NUL in a target"] = func(c *Catalogue) { c.versions[3].Target = "a\x00" }
	cases["long archive name"] = func(c *Catalogue) { c.States[1].Archive = strings.Repeat("n", 201) }
	for _, typ := range []string{"h", "p", "D"} {
		cases["type "+typ] = func(c *Catalogue) { c.versions[0].Type = typ }
	}
	cases["path order"] = func(c *Catalogue) { slices.Reverse(c.versions) }
	cases["same version twice"] = func(c *Catalogue) { c.versions[2].Size = c.versions[1].Size }
	cases["two versions in one state"] = func(c *Catalogue) { c.versions[2].In = [][2]int{{2, 3}} }
	cases["version order"] = func(c *Catalogue) { c.versions[1], c.versions[2] = c.versions[2], c.versions[1] }
	cases["no state"] = func(c *Catalogue) { c.versions[0].In = nil }
	cases["ranges that touch"] = func(c *Catalogue) { c.versions[0].In = [][2]int{{1, 1}, {2, 2}} }
	cases["negative size"] = func(c *Catalogue) { c.versions[1].Size = -1 }
	cases["file from the year 10000"] = func(c *Catalogue) { c.versions[1].Mtime = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC) }
	cases["state from the year 10000"] = func(c *Catalogue) { c.States[2].Time = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC) }
	cases["state without name"] = func(c *Catalogue) { c.States[1].Archive = "" }
	cases["state twice"] = func(c *Catalogue) { c.States[1].Archive = c.States[0].Archive }
	cases["state order"] = func(c *Catalogue) { c.States[1].Time = t0 }
	cases["number twice"] = func(c *Catalogue) {
		c.States = append(c.States, c.States[2])
		c.States[3].Archive += "x"
		c.States[3].Time = c.States[3].Time.Add(1)
		c.States[3].Unknown = true
	}
	cases["number zero"] = func(c *Catalogue) { c.States[0].Seq = 0; c.versions = nil }
	cases["numbers not ascending"] = func(c *Catalogue) { c.States[0].Seq, c.States[1].Seq = 2, 1; c.versions = nil }
	cases["number above the last"] = func(c *Catalogue) { c.last = 2 }
	for name, spoil := range cases {
		c := small()
		spoil(c)
		if _, err := Decode(seal(t, head, body(c, true))); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Decode(seal(t, head, body(small(), true))); err != nil {
		t.Errorf("unspoilt: %v", err)
	}

	// Written by hand: what no catalogue in memory can express.
	one := &Catalogue{States: []State{{Seq: 1, Archive: "a", Time: t0}}, last: 1}
	states := body(one, true)
	states = states[:len(states)-1] // without the number of paths (0)
	dir := func(ranges ...byte) []byte {
		return append(append(bytes.Clone(states), 1, 1, 'd', 1, 'd'), ranges...)
	}
	huge := binary.AppendUvarint(nil, 1<<63)
	if _, err := Decode(seal(t, head, dir(1, 0, 0))); err != nil {
		t.Fatalf("the hand-written body is wrong: %v", err)
	}
	for name, b := range map[string][]byte{
		"range starts after the states": dir(1, 1, 0),
		"range ends after the states":   dir(1, 0, 1),
		"huge range":                    dir(append([]byte{1, 0}, huge...)...),
		"huge start":                    dir(append(append([]byte{1}, huge...), 0)...),
		"many ranges":                   dir(huge...),
		"many paths":                    append(bytes.Clone(states), huge...),
		"path without versions":         append(bytes.Clone(states), 1, 1, 'd', 0),
		"long path":                     append(append(bytes.Clone(states), 1), huge...),
		"path one byte too long":        append(bytes.Clone(states), 1, 1),
		"flag":                          append(append([]byte{2}, states[1:]...), 0),
		"overlong number":               bytes.Repeat([]byte{0xff}, 40),
		"path of 4097 bytes":            append(append(bytes.Clone(states), 1), appendString(nil, strings.Repeat("n", 4097))...),
	} {
		if _, err := Decode(seal(t, head, b)); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A path that is refused must cost little more than its own size, however many
// segments it has, and the error must not carry it along.
func TestDecodeHugePath(t *testing.T) {
	const size = 8 << 20
	for name, p := range map[string]string{
		"slashes":            "a" + strings.Repeat("/", size),
		"clean but internal": ".stversions" + strings.Repeat("/a", size/2),
		"control bytes":      "a/../" + strings.Repeat("\x01", size),
	} {
		c := small()
		c.versions = c.versions[:1]
		c.versions[0].Path = p
		b := seal(t, head, body(c, true))
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := Decode(b)
		runtime.ReadMemStats(&after)
		if !errors.Is(err, ErrCorrupt) {
			t.Fatalf("%s: %v", name, err)
		}
		if n := len(err.Error()); n > 500 {
			t.Errorf("%s: the error has %d bytes", name, n)
		}
		// Unpacking into a growing buffer alone takes about 6 times the size.
		if n := (after.TotalAlloc - before.TotalAlloc) / size; n > 12 {
			t.Errorf("%s: allocated %d times the unpacked size", name, n)
		}
	}
}

// borg lists a further hard link of a file as a file without size whose target
// is the first path. The target must survive, it is what tells them apart.
func TestHardLinkKeepsTarget(t *testing.T) {
	l := &lists{}
	l.Add(file("first", 5, 0), borg.Item{Path: "second", Type: "-", Mtime: t0, Target: "first"})
	c, err := Decode(mustEncode(t, build(l)))
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Of("second"); len(got) != 1 || got[0].Type != "-" || got[0].Size != 0 || got[0].Target != "first" {
		t.Errorf("%+v", got)
	}
}

// tooLong are paths over the limits.
var tooLong = map[string]string{
	"bytes":  strings.Repeat("n", syncname.MaxPath+1),
	"levels": strings.Repeat("d/", syncname.MaxLevels) + "x",
	"NUL":    "a\x00b",
}

// What Decode refuses must not get into a catalogue: a device could not use
// anything of what its hub sends.
func TestAddLeavesOutTooLong(t *testing.T) {
	l := &lists{}
	items := []borg.Item{file("ok", 1, 0), link("target", strings.Repeat("n", syncname.MaxPath)), link("target2", strings.Repeat("n", syncname.MaxPath+1)), link("target3", "a\x00")}
	for _, p := range tooLong {
		items = append(items, file(p, 1, 0))
	}
	l.Add(items...)
	c := build(l)
	if n := len(at(c, 1, "")); n != 2 || c.LeftOut != 5 {
		t.Fatalf("%d entries, %d left out", n, c.LeftOut)
	}
	if _, err := Decode(mustEncode(t, c)); err != nil {
		t.Fatal(err)
	}
}

// Folders that no entry stands for cost as much as entries.
func TestTooManyFolders(t *testing.T) {
	c := small()
	c.versions = nil
	deep := strings.Repeat("/d", syncname.MaxLevels-2)
	for i := range syncname.MaxFolders/(syncname.MaxLevels-1) + 1 {
		c.versions = append(c.versions, Version{Path: fmt.Sprintf("%06d%s/f", i, deep), Type: "-", In: [][2]int{{1, 1}}})
	}
	if _, err := Encode(c); !errors.Is(err, ErrTooLarge) {
		t.Errorf("Encode: %v", err)
	}
	if _, err := Decode(seal(t, head, body(c, true))); !errors.Is(err, ErrCorrupt) {
		t.Errorf("Decode: %v", err)
	}
	c.versions = c.versions[1:]
	if _, err := Decode(mustEncode(t, c)); err != nil {
		t.Errorf("at the limit: %v", err)
	}
}

func TestSizeLimit(t *testing.T) {
	if maxUnpacked != 256<<20 || maxRanges != 2_000_000 {
		t.Errorf("limit is %d", maxUnpacked)
	}
	b := mustEncode(t, small())
	size := len(head) + len(body(small(), true)) + sha256.Size
	if _, err := decode(b, size); err != nil {
		t.Errorf("at the limit: %v", err)
	}
	if _, err := decode(b, size-1); !errors.Is(err, ErrCorrupt) {
		t.Errorf("above the limit: %v", err)
	}
	if _, err := encode(small(), size); err != nil {
		t.Errorf("at the limit: %v", err)
	}
	if _, err := encode(small(), size-1); !errors.Is(err, ErrTooLarge) {
		t.Error("Encode wrote what Decode refuses")
	}
}

// Encode must not write what Decode refuses.
func TestEncodeRefuses(t *testing.T) {
	l := &lists{}
	l.Add(borg.Item{Path: "f", Type: "-", Size: -1})
	if _, err := Encode(build(l)); err == nil {
		t.Error("negative size accepted")
	}
	l = &lists{}
	l.Add(borg.Item{Path: "f", Type: "-", Mtime: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)})
	if _, err := Encode(build(l)); err == nil {
		t.Error("year 10000 accepted")
	}
}

// Whatever a hub sends: no panic, and what is accepted is a sound catalogue.
func FuzzDecode(f *testing.F) {
	f.Add(body(small(), true))
	f.Add(body(&Catalogue{}, true))
	f.Add(body(build(cataloguetest.Random(1, 5)), true))
	f.Fuzz(func(t *testing.T, b []byte) {
		c, err := Decode(seal(t, head, b))
		if err != nil {
			if !errors.Is(err, ErrCorrupt) {
				t.Fatal(err)
			}
			return
		}
		again, err := Decode(mustEncode(t, c))
		if err != nil || !reflect.DeepEqual(again, c) {
			t.Fatalf("accepted, but does not survive a round trip: %v", err)
		}
		for _, st := range c.States {
			at(c, st.Seq, "a")
		}
		c.Drop("x")
	})
}

func BenchmarkReference(b *testing.B) {
	l := cataloguetest.Reference()
	c := build(l)
	n := len(slices.Collect(c.All()))
	if len(c.States) != 263 || n != 69_000 {
		b.Fatalf("%d states, %d versions", len(c.States), n)
	}
	enc := mustEncode(b, c)
	b.Run("Decode", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := Decode(enc); err != nil {
				b.Fatal(err)
			}
		}
		b.ReportMetric(float64(len(enc)), "encoded-bytes")
	})
	b.Run("Encode", func(b *testing.B) {
		for b.Loop() {
			mustEncode(b, c)
		}
	})
	b.Run("AtRoot", func(b *testing.B) {
		for b.Loop() {
			for range c.At(200, "") {
			}
		}
	})
	b.Run("Revision", func(b *testing.B) {
		for b.Loop() {
			c.Revision()
		}
	})
	b.Run("Build", func(b *testing.B) {
		for b.Loop() {
			build(l)
		}
	})
	b.Run("Add", func(b *testing.B) {
		last := l.Archives[262]
		for b.Loop() {
			b.StopTimer()
			c, err := Decode(enc)
			if err != nil {
				b.Fatal(err)
			}
			c.Drop(last.Name)
			b.StartTimer()
			if err := c.Add(last, l.Items[last.Name]); err != nil {
				b.Fatal(err)
			}
		}
	})
}
