#!/usr/bin/env bash
# End-to-end check of Python CPU profiling (py-spy) against real targets.
#
# Usage: test/e2e/python-pyspy.sh <profiler-python-image>
#
# py-spy finds thread names by walking the target's module table. When it looks
# for that table in the wrong place it reads garbage instead: at best the names
# are missing, at worst it walks zeroed memory without end and the target stays
# stopped. CPython 3.14.5 moved the table, so 3.14 is checked on both sides of
# the move.
set -euo pipefail

image=${1:?usage: $0 <profiler-python-image>}
work=$(mktemp -d)
containers=()
cleanup() {
	if [ ${#containers[@]} -gt 0 ]; then docker rm -f "${containers[@]}" >/dev/null 2>&1 || true; fi
	rm -rf "$work"
}
trap cleanup EXIT

# The large zeroed buffer and the object churn are what turn a wrong table
# address into an endless walk.
cat >"$work/app.py" <<'PY'
import threading, time
buf = bytes(1 << 30)  # lazily mapped: costs address space, not memory
def churn():
    keep = []
    while True:
        keep.append([{} for _ in range(200)])
        if len(keep) > 300:
            keep.clear()
        time.sleep(0.002)
def busy():
    while True:
        sum(i * i for i in range(2000))
        time.sleep(0.001)
threading.Thread(target=churn, name="churn-worker").start()
threading.Thread(target=busy, name="busy-worker").start()
PY
chmod 0644 "$work/app.py"

# profile <target>: prints the decompressed raw profile, or the agent's output
# on stderr and returns 1.
profile() {
	local agent="$1-agent" file
	docker run -d --name "$agent" --privileged --pid="container:$1" --entrypoint /app/agent "$image" \
		--target-container-id e2e --target-container-runtime containerd \
		--target-container-runtime-path /run/containerd --pid 1 --lang python \
		--profiling-tool pyspy --output-type raw --duration 5s \
		--grace-period-ending 30s --compressor-type gzip >/dev/null
	for _ in $(seq 1 45); do
		docker logs "$agent" 2>&1 | grep -q '"type":"\(result\|error\)"' && break
		sleep 1
	done
	file=$(docker logs "$agent" 2>&1 | grep -o '"file":"[^"]*"' | cut -d'"' -f4 || true)
	if [ -z "$file" ]; then
		docker logs "$agent" >&2
		docker rm -f "$agent" >/dev/null
		return 1
	fi
	docker cp -q "$agent:$file" "$work/$1.gz"
	docker rm -f "$agent" >/dev/null
	gzip -dc "$work/$1.gz"
}

targets=(python:3.12-alpine python:3.14.4-alpine python:3.14.6-alpine python:3.14.6-slim)
for i in "${!targets[@]}"; do
	# The agent is registered here too: profile runs in a subshell, so an entry
	# it added itself would be lost and the agent would outlive a cancelled run.
	containers+=("t-pyspy-$$-$i" "t-pyspy-$$-$i-agent")
	docker run -d --name "t-pyspy-$$-$i" -v "$work/app.py:/app.py:ro" "${targets[$i]}" python /app.py >/dev/null
done
sleep 3

failed=0
for i in "${!targets[@]}"; do
	if ! out=$(profile "t-pyspy-$$-$i"); then
		echo "FAIL ${targets[$i]}: no profile"; failed=1
	elif ! grep -q 'busy-worker' <<<"$out"; then
		echo "FAIL ${targets[$i]}: profile has no thread names"; failed=1
	else
		echo "ok   ${targets[$i]}: $(wc -l <<<"$out") stacks, threads named"
	fi
done

exit "$failed"
