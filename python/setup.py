"""Tag the wheel with the platform of the bundled Go executable.

scripts/build_wheels.py sets ``zipftrace_PLAT`` (for example ``win_amd64``) for each
build. The wheel then becomes ``py3-none-<platform>``: it works with any Python 3
but only on that platform, and pip picks the matching one automatically.
Without the variable (for example ``pip install -e``) a normal pure wheel is made.
"""
import os

from setuptools import setup
from setuptools.command.bdist_wheel import bdist_wheel


class PlatformWheel(bdist_wheel):
    def finalize_options(self):
        super().finalize_options()
        if os.environ.get("zipftrace_PLAT"):
            self.root_is_pure = False  # the wheel contains a platform-specific binary

    def get_tag(self):
        plat = os.environ.get("zipftrace_PLAT")
        if plat:
            return "py3", "none", plat
        return super().get_tag()


setup(cmdclass={"bdist_wheel": PlatformWheel})
