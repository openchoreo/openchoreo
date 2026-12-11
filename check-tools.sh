#!/usr/bin/env bash
set -o pipefail

# Markdown table containing the tool version bounds and check commands.
CONTRIBUTOR_DOCS="$(dirname "$0")/docs/contributors/contribute.md"

missingTools=()

checkVersion() {
  commandName=$1
  minVersion=$2
  maxVersion=$3
  versionCommand=$4

  currentVersion=$(eval "${versionCommand}")

  if [ "$(printf '%s\n%s\n%s\n' "${minVersion}" "${currentVersion}" "${maxVersion}" | sort -V | sed -n 2p)" = "${currentVersion}" ]; then
    echo -e "\033[32mThe '${commandName}' version '${currentVersion}' is OK\033[0m"
  else
    echo -e "\033[31mThe '${commandName}' version '${currentVersion}' needs to be in between '${minVersion}' and '${maxVersion}'\033[0m"
    missingTools+=("${commandName} (version ${currentVersion:-unavailable}; required ${minVersion}–${maxVersion})")
  fi
}

# Tool version checks are defined in CONTRIBUTOR_DOCS.
if ! awk -F'|' '
  {
    for (i = 1; i <= NF; i++) {
      gsub(/^[[:space:]]+|[[:space:]]+$/, "", $i)
      gsub(/`/, "", $i)
    }
  }
  $2 != "" && $2 != "Tool" && $2 != "---" {
    print $2 "\t" $3 "\t" $4 "\t" $5
  }
' "${CONTRIBUTOR_DOCS}" | {
  while IFS=$'\t' read -r commandName minVersion maxVersion versionCommand; do
    displayName=${commandName}
    if [ "${commandName}" = "Kubectl Server" ]; then
      displayName="${commandName} (context=$(kubectl config current-context))"
    fi
    checkVersion "${displayName}" "${minVersion}" "${maxVersion}" "${versionCommand}"
  done

  if ((${#missingTools[@]} > 0)); then
    echo -e "\n\033[31mThe following tools/checks are missing or invalid:\033[0m"
    printf '  - %s\n' "${missingTools[@]}"
    exit 1
  fi
}; then
  exit 1
fi

echo -e "\n\033[32mAll required tools are available and have supported versions.\033[0m"
