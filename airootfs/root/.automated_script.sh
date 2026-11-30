#!/bin/bash
# Live system: start the Archelon installer on the first console. Other consoles
# (Alt+F2...) give a root shell.
if [[ $(tty) == /dev/tty1 ]]; then
  /usr/local/bin/archelon-install || true
  echo
  echo "  You're in the live system's shell. Run archelon-install to start again."
fi
