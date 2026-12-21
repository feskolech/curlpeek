ARG BASE=ubuntu:24.04
FROM ${BASE}
RUN apt-get update \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      bash ca-certificates curl dnsmasq-base git gnupg iptables lsb-release procps \
      python3 sudo systemd unzip wget xz-utils zsh zstd \
 && useradd -m -s /bin/bash dev \
 && printf 'Defaults logfile=/out/sudo.log,loglinelen=0\ndev ALL=(ALL) NOPASSWD:ALL\n' > /etc/sudoers.d/dev
COPY systemctl /usr/local/bin/systemctl
COPY entry.sh /entry.sh
RUN chmod 755 /usr/local/bin/systemctl /entry.sh
