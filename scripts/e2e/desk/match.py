"""Pure text logic of the desktop driver (no D-Bus, no AT-SPI):
normalisation, tray menu flattening, full or substring matching and close
candidates for error messages."""
import difflib
import re

OBJ = "￼"  # AT-SPI places this where a child object sits in a text


class NotFound(LookupError):
    def __init__(self, pattern, candidates):
        super().__init__(f"nothing matches {pattern!r}; closest: {candidates}")
        self.pattern = pattern
        self.candidates = candidates


def norm(text):
    return " ".join((text or "").replace(OBJ, " ").split())


def menu_label(label):
    return norm(re.sub(r"_(.)", r"\1", label or ""))


def flatten(layout):
    out = []

    def walk(node, depth):
        i, props, children = node
        if not props.get("visible", True):  # dbusmenu: an invisible item (and its submenu) is not shown
            return
        if depth > 0 and props.get("type") != "separator":
            out.append({"id": i, "label": menu_label(props.get("label", "")),
                        "enabled": bool(props.get("enabled", True)), "depth": depth, "header": False})
        for c in children:
            walk(c, depth + 1)
    walk(layout, 0)
    if out and out[0]["depth"] == 1 and not out[0]["enabled"]:
        out[0]["header"] = True
    return out


def matches(text, pattern, contains=False):
    rx = re.compile(pattern, re.I | re.S)
    t = norm(text)
    return bool(rx.search(t) if contains else rx.fullmatch(t))


def filter_texts(texts, pattern, contains=False):
    return [norm(t) for t in texts if matches(t, pattern, contains)]


def closest(labels, pattern, n=5):
    plain = re.sub(r"[\\^$.*+?()\[\]{}|]", "", pattern)
    by_lower = {}
    for label in labels:
        by_lower.setdefault(label.lower(), label)
    hits = difflib.get_close_matches(plain.lower(), list(by_lower), n=n, cutoff=0.3)
    return [by_lower[h] for h in hits] or list(labels[:n])


def pick(items, pattern, key="label"):
    for it in items:
        if matches(it[key], pattern):
            return it
    raise NotFound(pattern, closest([norm(i[key]) for i in items], pattern))
