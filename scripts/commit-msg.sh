#!/bin/sh
# commit-msg: reject Co-authored-by trailers. A commit names its author and
# Signed-off-by and credits no co-author, person or tool. Comment lines and the
# verbose diff below the scissors line are ignored, as Git discards them.

msg=${1:?commit message path required}

if sed '/^# -* >8 -*$/q' "$msg" | grep -v '^#' | grep -qi '^[[:space:]]*co-authored-by:'; then
	printf 'commit-msg: remove the Co-authored-by trailer; the author and\n' >&2
	printf 'Signed-off-by identify who wrote the commit.\n' >&2
	exit 1
fi

# `git commit -m "subject\n\nbody"` keeps the backslash escapes literally, so
# the whole message lands on one subject line. Reject a literal \n outside a
# `code` or "quoted" span; pass the message with -F and a heredoc instead.
escaped=$(sed '/^# -* >8 -*$/q' "$msg" | grep -v '^#' | sed -e 's/`[^`]*`//g' -e 's/"[^"]*"//g' | grep -n '\\n')
if [ -n "$escaped" ]; then
	printf 'commit-msg: literal \\n escape found; the message was not split into lines.\n' >&2
	printf 'Write real newlines (git commit -s -F - <<EOF), or quote a literal \\n in backticks:\n' >&2
	printf '%s\n' "$escaped" | cut -c1-120 >&2
	exit 1
fi
