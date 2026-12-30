package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/versions"
)

// versionAt is the version that a restore by time would take of the one path of
// req, for what needs a version ID.
func versionAt(ctx context.Context, s api.Full, req model.RestoreRequest) (string, error) {
	v, err := s.Versions(ctx, model.VersionsRequest{Pool: req.Pool, Path: req.Paths[0]})
	if err != nil {
		return "", err
	}
	if v.HubUnknown != "" {
		return "", model.Errorf(model.KindConflict, "%s", v.HubUnknown)
	}
	f, ok := versions.PickVersion(v, *req.At)
	if !ok {
		return "", model.Errorf(model.KindNotFound, "no version of %s at or before %s", orRoot(v.Path), versions.TimeText(*req.At))
	}
	return f.ID, nil
}

// askCopyBytes is the size from which a copy beside the original is asked
// about.
const askCopyBytes = 1_000_000_000

// confirmCopy asks before a large copy: it goes to every device.
func (a *App) confirmCopy(cmd *cobra.Command, s api.Full, req model.RestoreRequest) error {
	v, err := s.RestorePreview(cmd.Context(), req)
	switch {
	case model.KindOf(err) == model.KindConflict && model.CodeOf(err) != model.CodePoolFolderMissing: // the restore may work all the same
		return model.Errorf(model.KindConflict, "cannot tell how large the copy is (%v); --yes makes it without asking", err)
	case err != nil || v.Bytes < askCopyBytes:
		return err
	case !v.Fits: // no question about what cannot work
		return model.Errorf(model.KindConflict, "not enough free space for the copy: it has %s, free are %s (a reserve is kept, too)", humanBytes(v.Bytes), humanBytes(v.FreeBytes))
	case !v.Reachable:
		return model.Errorf(model.KindConflict, "the hub does not answer: the version cannot be fetched now")
	}
	if !a.terminal() {
		return usagef("the copy has %s and goes to every device of the pool; add --yes to make it without a terminal", humanBytes(v.Bytes))
	}
	fmt.Fprintf(a.Stderr, "Copy %s to every device of the pool? [y/N] ", humanBytes(v.Bytes))
	if !a.saidYes(cmd) {
		fmt.Fprintln(a.Stderr, "Aborted.")
		return exitError{1}
	}
	return nil
}

func (a *App) previewRestore(ctx context.Context, s api.Full, req model.RestoreRequest, note string) error {
	v, err := s.RestorePreview(ctx, req)
	if err != nil {
		return err
	}
	v.Reasons, v.RefusedEntries = nonNil(v.Reasons), nonNil(v.RefusedEntries)
	if note != "" && a.json { // the JSON object has no place for it
		fmt.Fprintln(a.Stderr, note)
	}
	return a.out(v, func(w io.Writer) {
		if note != "" {
			fmt.Fprintln(w, note)
		}
		printPreview(w, req, v)
	})
}

// printPreview words a preview; counts of 0 are left out.
func printPreview(w io.Writer, req model.RestoreRequest, v model.RestorePreview) {
	// only in place can there be nothing to do: elsewhere even an empty folder is new
	nothing := req.InPlace && v.Back+v.Changed+v.Dirs+v.Refused == 0
	if nothing {
		fmt.Fprintln(w, "Nothing to do.")
	} else {
		fmt.Fprintln(w, "Nothing is written now. A restore would do this:")
	}
	line := func(n int, one, many, rest string) {
		if n > 0 {
			fmt.Fprintf(w, "  %s %s\n", filesAre(n, one, many), rest)
		}
	}
	if req.InPlace {
		line(v.Back, "comes", "come", "back")
		line(v.Changed, "gets its", "get their", "old content")
	} else { // into a place of its own, where everything is new
		line(v.Back+v.Changed, "is", "are", "written")
	}
	switch {
	case v.Dirs == 0:
	case req.InPlace && v.Dirs == 1:
		fmt.Fprintln(w, "  1 folder comes back")
	case req.InPlace:
		fmt.Fprintf(w, "  %d folders come back\n", v.Dirs)
	case v.Dirs == 1:
		fmt.Fprintln(w, "  1 folder is created")
	default:
		fmt.Fprintf(w, "  %d folders are created\n", v.Dirs)
	}
	line(v.Unchanged, "is", "are", "already the same")
	line(v.Stay, "stays, although it did", "stay, although they did", "not exist then")
	line(v.NewerKept, "has", "have", "a newer kept version than the backup's (see their history)")
	if v.Refused > 0 {
		fmt.Fprintf(w, "  %s cannot be restored:\n", filesText(v.Refused))
		for _, r := range v.Reasons {
			fmt.Fprintf(w, "    %s\n", escapeControl(r))
		}
		if more := v.Refused - len(v.Reasons); more > 0 {
			fmt.Fprintf(w, "    … and %d more\n", more)
		}
	}
	if nothing {
		return
	}
	if v.FreeBytes < 0 {
		fmt.Fprintf(w, "Size: %s\n", humanBytes(v.Bytes))
	} else {
		fmt.Fprintf(w, "Size: %s (free: %s)\n", humanBytes(v.Bytes), humanBytes(v.FreeBytes))
	}
	if !v.Fits {
		fmt.Fprintln(w, "There is not enough free space: the restore would be refused.")
	}
	if !v.Reachable {
		fmt.Fprintln(w, "The hub does not answer: the version cannot be fetched now.")
	}
	switch {
	case req.Beside && v.Name == "":
		fmt.Fprintln(w, "There would be no copy.")
	case req.Beside:
		fmt.Fprintf(w, "The copy would be called %s.\n", escapeControl(v.Name))
	case req.InPlace:
		kept := ""
		if v.KeepVersionsS > 0 {
			kept = " for up to " + keepText(v.KeepVersionsS) + ", shorter if the file changes often"
		}
		fmt.Fprintf(w, "It applies on all devices. The current state is kept as an earlier version on this device%s.\n", kept)
		if v.Paused {
			fmt.Fprintln(w, "Syncing is paused: the other devices get the change when it is resumed.")
		}
		if !v.InSync {
			fmt.Fprintln(w, "This device is not in sync with the pool: another device may have newer files.")
		}
		if v.Conflicts > 0 {
			fmt.Fprintf(w, "The pool has %s (blackup pool conflicts %s).\n", countCopies(v.Conflicts), escapeControl(shellArg(req.Pool)))
		}
	}
}

func countCopies(n int) string {
	if n == 1 {
		return "1 conflict copy"
	}
	return fmt.Sprintf("%d conflict copies", n)
}
