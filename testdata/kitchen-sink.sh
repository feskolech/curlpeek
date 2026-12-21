#!/usr/bin/env bash
# Harmless script that triggers every section of the report.
set -e
echo 'export DEMO=1' >> ~/.bashrc
mkdir -p ~/.demo && echo a > ~/.demo/a && echo b > ~/.demo/b
echo "$1" > ~/.demo/arg
sudo cp /bin/true /usr/local/bin/demo-suid && sudo chmod 4755 /usr/local/bin/demo-suid
sudo useradd -r demo-user
printf '[Service]\nExecStart=/bin/true\n[Install]\nWantedBy=multi-user.target\n' | sudo tee /etc/systemd/system/demo.service >/dev/null
sudo systemctl enable --now demo.service
echo '* * * * * root true' | sudo tee /etc/cron.d/demo >/dev/null
sudo rm /etc/issue.net
curl -s -o /dev/null https://example.com
curl -s -o /dev/null --max-time 5 http://1.1.1.1/ || true
mktemp >/dev/null
touch "$HOME/$(printf 'evil\033[31mname')"
