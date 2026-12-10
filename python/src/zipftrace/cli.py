"""The ``zipftrace`` command: forwards all arguments to the bundled executable."""
import subprocess
import sys

from ._binary import binary_path


def main() -> None:
    try:
        sys.exit(subprocess.call([binary_path(), *sys.argv[1:]]))
    except FileNotFoundError as e:
        sys.exit(str(e))


if __name__ == "__main__":
    main()
