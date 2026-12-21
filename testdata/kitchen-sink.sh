#!/usr/bin/env bash
# Harmless script that triggers every section of the report.
set -e
echo 'export DEMO=1' >> ~/.bashrc
mkdir -p ~/.demo && echo a > ~/.demo/a && echo b > ~/.demo/b
echo "$1" > ~/.demo/arg
sudo cp /bin/true /usr/local/bin/demo-suid && sudo chmod 4755 /usr/local/bin/demo-suid
if command -v useradd >/dev/null; then sudo useradd -r demo-user; else sudo adduser -S demo-user; fi
if command -v systemctl >/dev/null; then
  printf '[Service]\nExecStart=/bin/true\n[Install]\nWantedBy=multi-user.target\n' | sudo tee /etc/systemd/system/demo.service >/dev/null
  sudo systemctl enable --now demo.service
else
  printf '#!/sbin/openrc-run\ncommand=/bin/true\n' | sudo tee /etc/init.d/demo >/dev/null
  sudo chmod 755 /etc/init.d/demo
  sudo rc-update add demo default
  sudo rc-service demo start
  sudo /etc/init.d/demo restart
fi
if command -v apt-get >/dev/null; then sudo apt-get install -y tree
elif command -v dnf >/dev/null; then sudo dnf install -y tree
elif command -v pacman >/dev/null; then sudo pacman -S --noconfirm tree
else sudo apk add tree; fi
sudo mkdir -p /etc/cron.d
echo '* * * * * root true' | sudo tee /etc/cron.d/demo >/dev/null
sudo rm /etc/shells
curl -s -o /dev/null https://example.com
curl -s -o /dev/null --max-time 5 http://1.1.1.1/ || true
mktemp >/dev/null
touch "$HOME/$(printf 'evil\033[31mname')"
