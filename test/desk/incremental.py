"""Skip-after-failure bookkeeping: tests of one module build on each other."""


class Incremental:
    def __init__(self):
        self._failed = {}

    def failed(self, module, test):
        self._failed.setdefault(module, test)

    def skip_reason(self, module):
        t = self._failed.get(module)
        return f"previous step failed: {t}" if t else None
