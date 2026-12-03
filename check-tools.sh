#!/usr/bin/env bash

missingTools=()

checkCommand() {
  cmdName=$1
  if ! command -v "${cmdName}" >/dev/null; then
    echo -e "\e[31mRequired command '${cmdName}' could not be found\e[0m"
    return 1
  fi
  return 0
}

checkVersion() {
  commandName=$1

  versionCheck=$(awk -F'|' -v tool="${commandName}" '
    {
      for (i = 1; i <= NF; i++) {
        gsub(/^[[:space:]]+|[[:space:]]+$/, "", $i)
        gsub(/`/, "", $i)
      }
    }
    $2 == tool {
      print $3 "\t" $4 "\t" $5
      exit
    }
  ' "$(dirname "$0")/docs/contributors/contribute.md")
  if [ -z "${versionCheck}" ]; then
    echo "Could not find version check for '${commandName}' in docs/contributors/contribute.md"
    exit 1
  fi
  IFS=$'\t' read -r minVersion maxVersion versionCommand <<< "${versionCheck}"

  case "${commandName}" in
    "Go Language") cmd=go ;;
    "GNU Make") cmd=make ;;
    "Kind") cmd=kind ;;
    "Docker Client"|"Docker Server") cmd=docker ;;
    "Kubectl Client"|"Kubectl Server") cmd=kubectl ;;
    "Kubebuilder") cmd=kubebuilder ;;
    "Helm") cmd=helm ;;
    "uv") cmd=uv ;;
    *) echo "Unknown tool '${commandName}'"; exit 1 ;;
  esac
  if ! checkCommand "$cmd"; then
    missingTools+=("${commandName} (${cmd} not found)")
    return
  fi

  currentVersion=$(eval "${versionCommand}")

  if [ "$(printf '%s\n%s\n%s\n' "${minVersion}" "${currentVersion}" "${maxVersion}" | sort -V | sed -n 2p)" = "${currentVersion}" ]; then
    echo -e "\033[32mThe '${commandName}' version '${currentVersion}' is OK\033[0m"
  else
    echo -e "\033[31mThe '${commandName}' version '${currentVersion}' needs to be in between '${minVersion}' and '${maxVersion}'\033[0m"
    missingTools+=("${commandName} (version ${currentVersion:-unavailable}; required ${minVersion}–${maxVersion})")
  fi
}

# Tool version checks are defined in docs/contributors/contribute.md.
checkVersion "Go Language"
checkVersion "GNU Make"
checkVersion "Kind"
checkVersion "Docker Client"
checkVersion "Docker Server"
checkVersion "Kubectl Client"
checkVersion "Kubectl Server"
checkVersion "Kubebuilder"
checkVersion "Helm"
checkVersion "uv"

if ((${#missingTools[@]} > 0)); then
  echo -e "\n\033[31mThe following tools/checks are missing or invalid:\033[0m"
  printf '  - %s\n' "${missingTools[@]}"
  exit 1
fi

echo -e "\n\033[32mAll required tools are available and have supported versions.\033[0m"
