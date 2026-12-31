#!/usr/bin/env bash
# End-to-end check of Ruby CPU profiling (rbspy) against real targets.
#
# Usage: test/e2e/ruby-rbspy.sh <profiler-ruby-image>
#
# rbspy only profiles the Ruby versions it was released with, down to the patch
# release, and refuses any other. Each target below is one the image must know.
set -euo pipefail

image=${1:?usage: $0 <profiler-ruby-image>}
work=$(mktemp -d)
containers=()
cleanup() {
	if [ ${#containers[@]} -gt 0 ]; then docker rm -f "${containers[@]}" >/dev/null 2>&1 || true; fi
	rm -rf "$work"
}
trap cleanup EXIT

app='def busy_worker; 20_000.times { |i| i * i }; end
loop { busy_worker; sleep 0.001 }'

# check <target image> <container> <output type>: profiles the container through
# the agent and prints one ok or FAIL line.
check() {
	local agent="$2-$3" file out
	docker run -d --name "$agent" --privileged --pid="container:$2" --entrypoint /app/agent "$image" \
		--target-container-id e2e --target-container-runtime containerd \
		--target-container-runtime-path /run/containerd --pid 1 --lang ruby \
		--profiling-tool rbspy --output-type "$3" --duration 5s \
		--grace-period-ending 30s --compressor-type gzip >/dev/null
	for _ in $(seq 1 45); do
		docker logs "$agent" 2>&1 | grep -q '"type":"\(result\|error\)"' && break
		sleep 1
	done
	file=$(docker logs "$agent" 2>&1 | grep -o '"file":"[^"]*"' | cut -d'"' -f4 || true)
	if [ -z "$file" ]; then
		echo "FAIL $1 $3: no profile: $(docker logs "$agent" 2>&1 | grep '"type":"error"' || true)"
		return 1
	fi
	docker cp -q "$agent:$file" "$work/$agent.gz"
	out=$(gzip -dc "$work/$agent.gz")
	if ! grep -q 'busy_worker' <<<"$out"; then
		echo "FAIL $1 $3: profile has no application frames"
		return 1
	fi
	echo "ok   $1 $3: $(wc -c <<<"$out") bytes, application frames named"
}

# An early and a late 3.3 release, the later series, and a musl build.
targets=(ruby:3.3.4-slim ruby:3.3.14-slim ruby:3.4.13-slim ruby:4.0.5-slim ruby:4.0.5-alpine ruby:4.1.0-slim)
# Every other format the agent accepts for rbspy is checked on one target.
formats=(speedscope callgrind summary summary-by-line)

runs=()
for i in "${!targets[@]}"; do
	target="t-rbspy-$$-$i"
	containers+=("$target" "$target-flamegraph")
	runs+=("${targets[$i]} $target flamegraph")
	docker run -d --name "$target" "${targets[$i]}" ruby -e "$app" >/dev/null
done
# A target of its own per format: rbspy pauses the process it samples.
for format in "${formats[@]}"; do
	target="t-rbspy-$$-$format"
	containers+=("$target" "$target-$format")
	runs+=("ruby:4.0.5-slim $target $format")
	docker run -d --name "$target" ruby:4.0.5-slim ruby -e "$app" >/dev/null
done
sleep 3

pids=()
for run in "${runs[@]}"; do
	read -r ruby target format <<<"$run"
	check "$ruby" "$target" "$format" &
	pids+=("$!")
done
failed=0
for pid in "${pids[@]}"; do wait "$pid" || failed=1; done

exit "$failed"
