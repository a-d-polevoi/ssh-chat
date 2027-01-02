#!/bin/sh
set -eu
umask 077
key="$HOME/.ssh/id_rsa"
if [ ! -e "$key" ]; then
    ssh-keygen -q -t rsa -N "" -C chatkey -f "$key"
fi
exec "$@"
