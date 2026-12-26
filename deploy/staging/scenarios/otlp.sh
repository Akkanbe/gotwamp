#!/usr/bin/env bash
# The sender's results reach the OpenTelemetry Collector (profile
# observability) over OTLP, under the names they have on /metrics:
#  1. every monitoring session arrives, with fresh results and the values of
#     the sender's own /metrics;
#  2. the collector stopped for 40 s: the sessions measure on, and once it is
#     back the queued results arrive.
set -euo pipefail
. "$(dirname "$0")/lib.sh"
otlp_url=${OTLP_METRICS_URL:-http://127.0.0.1:19464/metrics}
settle=${SETTLE:-27}
trap '"${compose[@]}" --profile observability start otel-collector >/dev/null 2>&1' EXIT

curl -fsS -o /dev/null "$otlp_url" || {
	echo "the OpenTelemetry Collector is not up: make staging-up PROFILES=observability" >&2
	exit 1
}

# received NAME LABELS: a value from the collector; metric reads the sender's.
received() { metrics_url=$otlp_url metric "$@"; }
# self NAME: a counter of the exporter, from the sender's /metrics.
self() { curl -fsS "$metrics_url" | awk -v n="$1" '$1 == n { print $2 }'; }
# fresh SINCE: every session has a result that ended after SINCE.
fresh() {
	local s t
	for s in r1-full r1-light-v6 r2-full-enc r2-light r3-stamp r3-full-ext; do
		t=$(received gotwamp_sender_last_run_timestamp_seconds "session=\"$s\"" | awk '{ printf "%.0f", $1 }')
		check "$s end time of the latest result at the collector" "$1" "${t:-0}" 9999999999
	done
}

"$netem" all clear >/dev/null
echo "1: delivery"
t=$(date +%s)
echo "  (waiting ${settle}s for a run or window of every session)"
sleep "$settle"
fresh "$t"
check "r2-light rtt median (s)" 0 "$(received gotwamp_sender_last_run_rtt_seconds 'session="r2-light",stat="median"')" 0.0005
check "r2-light loss ratio" 0 "$(received gotwamp_sender_last_run_loss_ratio 'session="r2-light"')" 0.01
a=$(received gotwamp_sender_packets_sent_total 'session="r2-light"')
b=$(metric gotwamp_sender_packets_sent_total 'session="r2-light"')
# The collector lags by the flush interval, so by a window or two.
check "r2-light packets sent, /metrics less collector" 0 "$(awk -v a="$a" -v b="$b" 'BEGIN { print b - a }')" 200
check "results failed" 0 "$(self gotwamp_otlp_results_failed_total)" 0

echo "2: collector stopped for 40s"
sent=$(self gotwamp_otlp_results_sent_total)
"${compose[@]}" --profile observability stop otel-collector >/dev/null 2>&1
t=$(date +%s)
sleep 40
w=$(metric gotwamp_sender_last_run_timestamp_seconds 'session="r2-light"' | awk '{ printf "%.0f", $1 }')
check "r2-light still measured, end time of the latest window" "$((t + 15))" "$w" 9999999999
"${compose[@]}" --profile observability start otel-collector >/dev/null 2>&1
echo "  (waiting 60s for the export to resume)"
sleep 60
fresh "$((t + 40))"
check "results sent since the collector stopped" 15 "$(($(self gotwamp_otlp_results_sent_total) - sent))" 9999
check "results dropped" 0 "$(self gotwamp_otlp_results_dropped_total)" 0
finish
