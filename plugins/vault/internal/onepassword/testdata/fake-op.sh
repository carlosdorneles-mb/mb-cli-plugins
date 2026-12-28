#!/bin/sh
# Stands in for "op run" in the tests. It works in the folder it is in:
#   calls    the arguments of each call, one line per call
#   environ  the environment of each call
#   pid      the process that waits, in the modes wait and stubborn
#   line     what the mode read got from its input
#   values/  the value of op://a/b/c, as a printf format, in a-b-c
# FAKE_OP chooses how it misbehaves.
dir=${0%/*}
echo "$*" >>"$dir/calls"
env >>"$dir/environ"
case "$FAKE_OP" in
  fail) echo "[ERROR] op says no" >&2; exit 1 ;;
  answer) printf '%s' "$FAKE_OP_ANSWER"; exit 0 ;;
  flood) exec head -c 20000000 /dev/zero ;;
  read) read -r line; echo "$line" >"$dir/line" ;;
  wait | stubborn)
    [ "$FAKE_OP" = wait ] || trap '' INT TERM HUP
    stty -echo
    echo $$ >"$dir/pid.new"
    mv "$dir/pid.new" "$dir/pid"
    exec sleep 60 ;;
esac
while [ "$1" != -- ]; do shift; done
shift
for name in $(env | sed -n 's/^\(MB_VAULT_REF_[0-9]*\)=op:.*/\1/p'); do
  case "$FAKE_OP" in
    raw) continue ;;
    partial) unset "$name"; FAKE_OP=; continue ;;
  esac
  eval "ref=\${$name#op://}"
  file=$dir/values/$(echo "$ref" | tr / -)
  [ -f "$file" ] || { echo "[ERROR] item not found" >&2; exit 1; }
  # The x keeps the line breaks at the end, which $() drops.
  value=$(printf "$(cat "$file")"; echo x)
  export "$name=${value%x}"
done
"$@" || exit
[ "$FAKE_OP" != late ] || exit 3
