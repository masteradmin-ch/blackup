"""Pure keyboard logic of the desktop driver (no X libraries), so its unit
test runs everywhere; xkeys.py does the XTest input on top of it."""

RETURN = 0xff0d


def keysym(ch):
    """The X keysym of one character: Latin-1 keysyms are the code point
    (so "@" is 0x40, not a name lookup that silently yields NoSymbol), other
    characters use the Unicode keysym range."""
    cp = ord(ch)
    if ch == "\n":
        return RETURN
    if 0x20 <= cp <= 0x7e or 0xa0 <= cp <= 0xff:
        return cp
    return 0x1000000 + cp
