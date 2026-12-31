#!/bin/zsh
set -eu
set -o pipefail
echo 'Create a dedicated Loxone admin API key on your Remote Two.'
echo 'Use a trusted LAN. The HTTP connection to the remote is unencrypted.'
read -r 'ip?Local IPv4 address of your Remote Two: '
if ! [[ "$ip" =~ '^(10\.|192\.168\.|172\.(1[6-9]|2[0-9]|3[01])\.)' && "$ip" =~ '^([0-9]{1,3}\.){3}[0-9]{1,3}$' ]]; then
  echo 'Enter a private IPv4 address.' >&2
  exit 1
fi
for part in ${(s:.:)ip}; do
  if (( part > 255 )) || [[ "$part" == 0?* ]]; then
    echo 'Invalid IPv4 address.' >&2
    exit 1
  fi
done
echo 'Enter your Web Configurator PIN at the password prompt.'
if ! key=$(/usr/bin/curl --noproxy '*' --fail --silent --show-error --max-time 30 \
  --user web-configurator --header 'Content-Type: application/json' \
  --data '{"name":"Loxone Remote Two","scopes":["admin"]}' \
  "http://$ip/api/auth/api_keys" | /usr/bin/plutil -extract api_key raw -o - -); then
  echo 'Could not create the key. Check the IP address and PIN, and check whether a key with this name already exists.' >&2
  exit 1
fi
[[ -n "$key" ]] || exit 1
printf '%s' "$key" | /usr/bin/pbcopy
unset key
echo 'Key copied. Approve the request on the remote if prompted.'
echo 'Paste the key into the battery API key field, then copy something else to clear it from the clipboard.'
