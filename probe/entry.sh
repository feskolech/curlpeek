#!/bin/bash
# entry.sh LIMIT_SECONDS SHELL [script args...]; the script is /script, results go to /out
limit=$1; shell=$2; shift 2
umask 022
mkdir -p /out/before /out/after /run/systemd/system
: > /out/systemctl.log; chmod 666 /out/systemctl.log

up=$(awk '/^nameserver/{print $2; exit}' /etc/resolv.conf)
echo "$up" > /out/upstream
dnsmasq -k --user=root --conf-file=/dev/null --log-queries --log-facility=/out/dns.log --no-resolv \
  --server="$up" --cache-size=0 --listen-address=127.0.0.1 --bind-interfaces &
sleep 0.3
echo 'nameserver 127.0.0.1' > /etc/resolv.conf

manifest() {
  find / -xdev \( -path /proc -o -path /sys -o -path /dev -o -path /out \) -prune -o \
    -printf '%y\t%m\t%s\t%T@\t%U\t%p\0' 2>/dev/null
}
watched() {
  for f in /etc/passwd /etc/group /etc/profile /etc/environment /etc/hosts /etc/crontab \
    /home/dev/.bashrc /home/dev/.profile /home/dev/.bash_profile /home/dev/.bash_login \
    /home/dev/.zshrc /home/dev/.zshenv /home/dev/.zprofile /home/dev/.config/fish/config.fish; do
    [ -f "$f" ] && head -c 262144 "$f" > "$1/${f//\//%}"
  done
}
packages() { dpkg-query -W -f '${Package}\n' 2>/dev/null | sort -u; }

packages > /out/pkgs.before; watched /out/before; manifest > /out/pre
conns() {
  { cat /out/conns; awk '$4 != "0A" && FNR > 1 {print $3}' /proc/net/tcp /proc/net/tcp6 2>/dev/null; } \
    | sort -u > /out/conns.new && mv /out/conns.new /out/conns
}
: > /out/conns
( while :; do conns; sleep 0.25; done ) & sampler=$!

cd /home/dev || exit 1
start=$(date +%s)
timeout -k 5 "$limit" runuser -u dev -- env HOME=/home/dev USER=dev LOGNAME=dev SHELL=/bin/bash \
  "$shell" -s -- "$@" < /script > /out/log 2>&1
echo $? > /out/rc
echo $(( $(date +%s) - start )) > /out/secs
sleep 0.5
kill $sampler; wait $sampler 2>/dev/null; conns

manifest > /out/post; watched /out/after; packages > /out/pkgs.after
comm -13 /out/pkgs.before /out/pkgs.after | while read -r p; do
  cat /var/lib/dpkg/info/"$p".list /var/lib/dpkg/info/"$p":*.list 2>/dev/null
done > /out/pkgfiles
tail -c 4000 /out/log > /out/logtail
exit 0
