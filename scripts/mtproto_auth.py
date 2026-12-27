"""Compatibility entry point for the local MTProto setup command."""
import os
import sys

if __name__ == "__main__":
    os.execvp("go", ["go", "run", "./cmd/mtproto-auth", *sys.argv[1:]])
