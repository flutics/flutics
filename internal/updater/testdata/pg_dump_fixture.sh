#!/usr/bin/env bash
# Fake pg_dump for tests when the admin role cannot bypass FORCE RLS.
set -euo pipefail
while [ $# -gt 0 ]; do
	if [ "$1" = "-f" ]; then
		cp "$(dirname "$0")/snapshot_list.dump" "$2"
		exit 0
	fi
	shift
done
exit 1