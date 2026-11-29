#!/bin/bash
# Live system: start the Archy47 installer on the first console. Other consoles
# (Alt+F2...) give a root shell.
if [[ $(tty) == /dev/tty1 ]]; then
  /usr/local/bin/archy47-install || true
  echo
  echo "  You're in the live system's shell. Run archy47-install to start again."
fi
