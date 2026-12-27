"""Fixtures of the desktop suite: one compose project per test module and
distribution run, skip after a failed step, artifacts on failure (spec §5, §7)."""
import os
import traceback

import pytest

import engine as eng
from cluster import Cluster
from incremental import Incremental

INC = Incremental()


def _module(item_or_request):
    return item_or_request.module.__name__.rsplit(".", 1)[-1]


def _collect(c, dest):
    """Collect artifacts; a broken collection never hides the real failure."""
    try:
        c.collect(dest)
    except BaseException as e:  # noqa: BLE001 - also a pytest-timeout Failed raised mid-collection
        try:
            os.makedirs(dest, exist_ok=True)
            with open(os.path.join(dest, "collect.error"), "w", encoding="utf-8") as f:
                f.write(traceback.format_exc())
        except OSError:
            pass
        if isinstance(e, KeyboardInterrupt):
            raise


@pytest.fixture(scope="module")
def cluster(request):
    distro = os.environ.get("DESK_DISTRO", "fedora")
    out = os.environ.get("DESK_OUT", os.path.join("out", "desk-e2e", "adhoc", distro))
    project = "desk-" + distro + "-" + _module(request).removeprefix("test_").replace("_", "-")
    c = Cluster(eng.Engine(eng.detect()), project, distro, out)
    started = False
    try:
        c.up()
        started = True
    finally:
        if not started:
            try:
                _collect(c, os.path.join(out, "setup-" + project))
            finally:
                c.down()
    yield c
    c.down()


def pytest_runtest_setup(item):
    reason = INC.skip_reason(_module(item))
    if reason:
        pytest.skip(reason)


@pytest.hookimpl(hookwrapper=True)
def pytest_runtest_makereport(item, call):
    rep = (yield).get_result()
    if rep.failed and rep.when in ("setup", "call"):
        INC.failed(_module(item), item.name)
        c = item.funcargs.get("cluster")
        if c is not None:
            _collect(c, os.path.join(c.out_dir, item.name))
