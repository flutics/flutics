#!/usr/bin/env bash
# Fixture dump includes snap_rls.items protected by FORCE RLS in production backups.
set -euo pipefail
while [ $# -gt 0 ]; do
	if [ "$1" = "-f" ]; then
		cp "$(dirname "$0")/snap_rls.dump" "$2"
		exit 0
	fi
	shift
done
exit 1