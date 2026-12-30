#!/bin/bash
# driverless wrapper for the fnOS package (cups/aio variants).
#
# Symptom: adding an IPP Everywhere network printer fails with
#   lpadmin: Unable to open PPD "/tmp/xxxx": Missing PPD-Adobe-4.x header on line 0
# Forensics on a real NAS (nsenter into the cupsd mount namespace):
#   ippfind's DNS-SD discovery succeeds, but the URI it builds still carries
#   the .local hostname (ipps://BRWxxxx.local:443/ipp/print). Resolving and
#   connecting to .local inside the private mount namespace fails, so
#   `driverless cat` prints "Cannot connect to printer with URI ..." to stderr
#   and emits an empty PPD. Rewriting the URI to a numeric address
#   (ipps://10.0.0.55:443/ipp/print) makes the real driverless return RC=0
#   with a valid 10KB PPD immediately. The web UI lists printers through the
#   Go backend's own mDNS, which does not use this chain - hence "listed but
#   cannot be added".
# Approach: in `cat` mode, resolve the DNS-SD service to a numeric
#   IP:port/resource-path URI with avahi-browse (bypassing the whole
#   ippfind/.local resolution chain) and hand that to the real driverless.
#   Retry over plain ipp if ipps fails. If resolution yields nothing, pass
#   through unchanged (never worse than stock). All other modes pass through.
# Notes from earlier iterations (do not regress):
#   - Never percent-decode the URI into spaces: CUPS httpSeparateURI rejects
#     hostnames containing spaces (BAD_HOSTNAME). Keep URI encoding intact.
#   - avahi-browse -p escapes spaces as \032 (decimal) and the 5th column is
#     a human-readable type name ("Secure Internet Printer"), not _ipps._tcp.
#     Unescape before comparing names; browse per regtype and match only the
#     service name.
real="/usr/lib/cups/driver/driverless.real"
[ -x "$real" ] || real="$(dirname "$0")/driverless.real"

dec() { printf '%b' "${1//%/\\x}"; }

# resolve <decoded service instance name> <regtype> -> prints "ip port rp"
# The name goes through ARGV (not -v, which would backslash-escape it again).
# Fields: 1=flag 2=iface 3=proto 4=name 5=type name 6=domain 7=host 8=IP
#         9=port 10=txt. Already browsed per regtype, so no column-5 match.
resolve() {
  avahi-browse -t -r -p "$2" 2>/dev/null | awk -F';' '
    function unesc(s,   out, i, c, n, v, j) {
      out = ""
      for (i = 1; i <= length(s); i++) {
        c = substr(s, i, 1)
        if (c != "\\") { out = out c; continue }
        i++; c = substr(s, i, 1)
        if (c == "\\") { out = out "\\"; continue }
        if (c == ";")  { out = out ";";  continue }
        if (c ~ /^[0-9]$/) {
          n = c
          if (substr(s, i+1, 1) ~ /^[0-9]$/) { n = n substr(s, i+1, 1); i++ }
          if (substr(s, i+1, 1) ~ /^[0-9]$/) { n = n substr(s, i+1, 1); i++ }
          v = 0
          for (j = 1; j <= length(n); j++) v = v*10 + (substr(n, j, 1) + 0)
          out = out sprintf("%c", v)
        } else {
          out = out c
        }
      }
      return out
    }
    BEGIN { name = ARGV[1]; ARGV[1] = "" }
    $1 == "=" && unesc($4) == name {
      rp = ""
      n = split($10, kv, " ")
      for (i = 1; i <= n; i++) {
        k = kv[i]; gsub(/"/, "", k)
        if (k ~ /^rp=/) rp = unesc(substr(k, 4))
      }
      if ($8 ~ /^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$/ && $9 ~ /^[0-9]+$/) {
        print $8, $9, rp
        exit
      }
    }' "$1"
}

if [ "$1" = "cat" ] && [ $# -ge 2 ]; then
  uri="$2"
  host="${uri#*://}"; host="${host%%/*}"
  case "$host" in
    *._tcp.local|*._tcp.local.)
      inst="${host%%._*}"
      name="$(dec "$inst")"
      case "$host" in
        *._ipps._tcp*) rt="_ipps._tcp"; alt="_ipp._tcp"; scheme="ipps" ;;
        *)             rt="_ipp._tcp";  alt="_ipps._tcp"; scheme="ipp" ;;
      esac
      read -r ip port rp <<EOF
$(resolve "$name" "$rt")
EOF
      if [ -z "$ip" ]; then
        read -r ip port rp <<EOF
$(resolve "$name" "$alt")
EOF
        [ -n "$ip" ] && scheme="$([ "$alt" = "_ipps._tcp" ] && echo ipps || echo ipp)"
      fi
      if [ -n "$ip" ] && [ -n "$port" ]; then
        rp="${rp#/}"; rp="${rp:-ipp/print}"
        newuri="$scheme://$ip:$port/$rp"
        "$real" cat "$newuri"
        rc=$?
        if [ "$rc" -ne 0 ] && [ "$scheme" = "ipps" ]; then
          exec "$real" cat "ipp://$ip:$port/$rp"
        fi
        exit "$rc"
      fi
      ;;
  esac
fi

exec "$real" "$@"