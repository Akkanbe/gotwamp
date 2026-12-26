#!/usr/bin/env bash
# Runs every scenario in turn; exits non-zero if any failed. monitoring.sh
# and otlp.sh need the observability profile and are skipped without it.
#   all.sh [SCENARIO...]    e.g. all.sh modes loss
set -uo pipefail
cd "$(dirname "$0")"
scenarios=("$@")
((${#scenarios[@]} > 0)) || scenarios=(modes delay-jitter forward-delay loss combined netem-matrix rate-padding monitoring otlp reload outage)
rc=0
for s in "${scenarios[@]}"; do
	echo "### $s"
	if [[ $s == monitoring ]] && ! curl -fsS -o /dev/null "${PROM_URL:-http://127.0.0.1:19090}/-/ready" 2>/dev/null; then
		echo "skipped: Prometheus is not up (make staging-up PROFILES=observability)"
		echo
		continue
	fi
	if [[ $s == otlp ]] && ! curl -fsS -o /dev/null "${OTLP_METRICS_URL:-http://127.0.0.1:19464/metrics}" 2>/dev/null; then
		echo "skipped: the OpenTelemetry Collector is not up (make staging-up PROFILES=observability)"
		echo
		continue
	fi
	./"$s".sh || rc=1
	echo
done
exit $rc
