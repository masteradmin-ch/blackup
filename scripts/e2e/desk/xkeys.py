"""Keyboard and pointer input for the blackup desktop e2e suite over XTest
(ctypes, no extra packages). Without a window manager the keys go to the
window that has X input focus."""
import ctypes
import ctypes.util
import contextlib
import os
import re
import subprocess
import sys
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from keys import keysym  # noqa: E402

X = ctypes.cdll.LoadLibrary(ctypes.util.find_library("X11"))
T = ctypes.cdll.LoadLibrary(ctypes.util.find_library("Xtst"))
X.XOpenDisplay.argtypes = [ctypes.c_char_p]
X.XOpenDisplay.restype = ctypes.c_void_p
X.XStringToKeysym.argtypes = [ctypes.c_char_p]
X.XStringToKeysym.restype = ctypes.c_ulong
X.XKeysymToKeycode.argtypes = [ctypes.c_void_p, ctypes.c_ulong]
X.XFlush.argtypes = [ctypes.c_void_p]
X.XCloseDisplay.argtypes = [ctypes.c_void_p]
X.XKeycodeToKeysym.argtypes = [ctypes.c_void_p, ctypes.c_ubyte, ctypes.c_int]
X.XKeycodeToKeysym.restype = ctypes.c_ulong
T.XTestFakeKeyEvent.argtypes = [ctypes.c_void_p, ctypes.c_uint, ctypes.c_int, ctypes.c_ulong]
T.XTestFakeMotionEvent.argtypes = [ctypes.c_void_p, ctypes.c_int, ctypes.c_int, ctypes.c_int, ctypes.c_ulong]
T.XTestFakeButtonEvent.argtypes = [ctypes.c_void_p, ctypes.c_uint, ctypes.c_int, ctypes.c_ulong]


@contextlib.contextmanager
def _display():
    """The default X display, closed again after each call (no leaked connection per call)."""
    d = X.XOpenDisplay(None)
    if not d:
        raise RuntimeError("no X display")
    try:
        yield d
    finally:
        X.XCloseDisplay(d)


def _keycode(d, name):
    return X.XKeysymToKeycode(d, X.XStringToKeysym(name.encode()))


def type_text(s, delay=0.01):
    with _display() as d:
        shift = _keycode(d, "Shift_L")
        for ch in s:
            ks = keysym(ch)
            kc = X.XKeysymToKeycode(d, ks)
            if not kc:
                raise RuntimeError(f"no keycode for {ch!r}")
            need_shift = X.XKeycodeToKeysym(d, kc, 0) != ks
            if need_shift:
                T.XTestFakeKeyEvent(d, shift, 1, 0)
            T.XTestFakeKeyEvent(d, kc, 1, 0)
            T.XTestFakeKeyEvent(d, kc, 0, 0)
            if need_shift:
                T.XTestFakeKeyEvent(d, shift, 0, 0)
            X.XFlush(d)
            time.sleep(delay)
        X.XFlush(d)


def key(name):
    with _display() as d:
        kc = _keycode(d, name)
        T.XTestFakeKeyEvent(d, kc, 1, 0)
        T.XTestFakeKeyEvent(d, kc, 0, 0)
        X.XFlush(d)


def combo(*names):
    """Press keys together, e.g. combo("Control_L", "a")."""
    with _display() as d:
        kcs = [_keycode(d, n) for n in names]
        for kc in kcs:
            T.XTestFakeKeyEvent(d, kc, 1, 0)
        for kc in reversed(kcs):
            T.XTestFakeKeyEvent(d, kc, 0, 0)
        X.XFlush(d)


def move(x, y):
    with _display() as d:
        T.XTestFakeMotionEvent(d, -1, int(x), int(y), 0)
        X.XFlush(d)


def click_at(x, y, button=1):
    with _display() as d:
        T.XTestFakeMotionEvent(d, -1, int(x), int(y), 0)
        T.XTestFakeButtonEvent(d, button, 1, 0)
        T.XTestFakeButtonEvent(d, button, 0, 0)
        X.XFlush(d)


def _visible_windows():
    """{window id: name} of the visible X windows."""
    ids = subprocess.run(["xdotool", "search", "--onlyvisible", "--name", "."],
                         capture_output=True, text=True, timeout=5).stdout.split()
    return {w: subprocess.run(["xdotool", "getwindowname", w], capture_output=True, text=True,
                              timeout=5).stdout.strip() for w in ids}


def focus_window(title_re):
    """Give the first visible window whose name fully matches the X input
    focus (there is no window manager in Xvfb to do it)."""
    names = _visible_windows()
    hits = [w for w, n in names.items() if re.fullmatch(title_re, n)]
    if not hits:
        raise LookupError(f"no visible window named {title_re!r}; have {sorted(set(names.values()))}")
    subprocess.run(["xdotool", "windowfocus", "--sync", hits[0]], check=True, timeout=5)
    return int(hits[0])


def close_window(title_re):
    """Send WM_DELETE_WINDOW to the first visible window whose name fully
    matches (there is no window manager in Xvfb; this is what its close
    button would send)."""
    names = _visible_windows()
    hits = [w for w, n in names.items() if re.fullmatch(title_re, n)]
    if not hits:
        raise LookupError(f"no visible window named {title_re!r}; have {sorted(set(names.values()))}")
    win = int(hits[0])

    class ClientMessage(ctypes.Structure):
        _fields_ = [("type", ctypes.c_int), ("serial", ctypes.c_ulong), ("send_event", ctypes.c_int),
                    ("display", ctypes.c_void_p), ("window", ctypes.c_ulong),
                    ("message_type", ctypes.c_ulong), ("format", ctypes.c_int),
                    ("data", ctypes.c_long * 5), ("pad", ctypes.c_long * 12)]
    X.XInternAtom.argtypes = [ctypes.c_void_p, ctypes.c_char_p, ctypes.c_int]
    X.XInternAtom.restype = ctypes.c_ulong
    X.XSendEvent.argtypes = [ctypes.c_void_p, ctypes.c_ulong, ctypes.c_int, ctypes.c_long, ctypes.c_void_p]
    with _display() as d:
        ev = ClientMessage()
        ev.type = 33  # ClientMessage
        ev.window = win
        ev.message_type = X.XInternAtom(d, b"WM_PROTOCOLS", 0)
        ev.format = 32
        ev.data[0] = X.XInternAtom(d, b"WM_DELETE_WINDOW", 0)
        X.XSendEvent(d, win, 0, 0, ctypes.byref(ev))
        X.XFlush(d)
        return win


if __name__ == "__main__":
    type_text(sys.argv[1])
