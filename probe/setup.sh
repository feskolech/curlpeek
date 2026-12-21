#!/bin/sh
# Turns a stock distribution image into the sandbox: common tools, an
# unprivileged user with sudo, and stand-ins for the service manager.
set -e
if command -v apt-get >/dev/null; then
  export DEBIAN_FRONTEND=noninteractive
  apt-get update
  apt-get install -y --no-install-recommends bash ca-certificates curl dnsmasq-base git gnupg iptables \
    lsb-release procps python3 sudo systemd unzip util-linux wget xz-utils zsh zstd
  apt-get clean
  # Newer Ubuntu defaults to sudo-rs, which cannot log commands to a file.
  if sudo --version 2>&1 | grep -q sudo-rs; then
    update-alternatives --set sudo /usr/bin/sudo.ws
  fi
elif command -v dnf >/dev/null; then
  dnf install -y --setopt=install_weak_deps=False bash ca-certificates curl dnsmasq findutils gawk git gnupg2 \
    iptables-nft procps-ng python3 sudo systemd tar unzip util-linux wget which xz zsh zstd
  dnf clean packages
elif command -v pacman >/dev/null; then
  pacman -Syu --noconfirm --needed bash ca-certificates curl dnsmasq findutils gawk git gnupg iptables \
    procps-ng python sudo systemd unzip util-linux wget which xz zsh zstd
  rm -rf /var/cache/pacman/pkg/*
elif command -v apk >/dev/null; then
  apk add bash ca-certificates curl dnsmasq git gnupg iptables openrc procps python3 runuser sudo unzip wget xz zsh zstd
  # The probe needs GNU find; the script under test should still see BusyBox.
  apk add --virtual .probe findutils
  cp "$(command -v find)" /curlpeek-find
  apk del .probe
else
  echo "unsupported image: needs apt, dnf, pacman or apk" >&2
  exit 1
fi

[ -e /curlpeek-find ] || ln -s "$(command -v find)" /curlpeek-find
if command -v useradd >/dev/null; then useradd -m -s /bin/bash dev; else adduser -D -s /bin/bash dev; fi
mkdir -p /etc/sudoers.d /usr/local/bin
cat > /etc/sudoers.d/dev <<'EOF'
Defaults logfile=/out/sudo.log,loglinelen=0
Defaults secure_path="/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
dev ALL=(ALL) NOPASSWD:ALL
EOF
chmod 440 /etc/sudoers.d/dev
if command -v systemctl >/dev/null; then
  mv /systemctl /usr/local/bin/systemctl
else
  rm /systemctl
  printf '#!/bin/sh\necho "rc-service $*" >> /out/systemctl.log 2>/dev/null\nexit 0\n' > /usr/local/bin/rc-service
  # Interprets /etc/init.d scripts, which installers may also run directly.
  printf '#!/bin/sh\necho "$*" >> /out/systemctl.log 2>/dev/null\nexit 0\n' > /sbin/openrc-run
  chmod 755 /usr/local/bin/rc-service /sbin/openrc-run
fi
rm -f /setup.sh
