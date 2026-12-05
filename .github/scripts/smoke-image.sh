#!/usr/bin/env bash
set -euo pipefail

image="bangumi-buddy:ci-$ARCH"
[[ $(docker image inspect --format '{{.Os}}/{{.Architecture}}' "$image") == "linux/$ARCH" ]]
container=$(docker run -d -p 127.0.0.1::6937 "$image")
cleanup() {
  if [[ $? != 0 ]]; then docker logs "$container"; fi
  docker rm -fv "$container" >/dev/null
}
trap cleanup EXIT
url="http://$(docker port "$container" 6937/tcp)"
page=$(curl -fsS --retry 15 --retry-connrefused --retry-delay 2 --max-time 10 "$url/")
grep -Fq '<title>BangumiBuddy</title>' <<< "$page"
token=$(curl -fsS --data 'grant_type=password&username=admin&password=admin123' "$url/apis/v1/token" | jq -er .access_token)
curl -fsS -H "Authorization: Bearer $token" "$url/apis/v1/system/upgrade" |
  jq -e --arg version "$VERSION" '.currentVersion == $version'
