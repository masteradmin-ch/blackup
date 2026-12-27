"""Distribution-run marks (spec §5: [D] scenarios run in both runs)."""
import os

import pytest

fedora_only = pytest.mark.skipif(os.environ.get("DESK_DISTRO", "fedora") != "fedora",
                                 reason="Fedora run only (spec §5)")
