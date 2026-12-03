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
  versionCommand=$2
  versionLine=$3
  versionExtractRegEx=$4

  versionBounds=$(awk -F'|' -v tool="${commandName}" '
    $2 ~ "^[[:space:]]*" tool "[[:space:]]*$" {
      gsub(/^[[:space:]]+|[[:space:]]+$/, "", $3)
      gsub(/^[[:space:]]+|[[:space:]]+$/, "", $4)
      print $3 " " $4
      exit
    }
  ' "$(dirname "$0")/docs/contributors/contribute.md")
  if [ -z "${versionBounds}" ]; then
    echo "Could not find version bounds for '${commandName}' in docs/contributors/contribute.md"
    exit 1
  fi
  read -r minVersion maxVersion <<< "${versionBounds}"

  cmd=$(echo "${versionCommand}" | cut -d " " -f1)
  if ! checkCommand "$cmd"; then
    missingTools+=("${commandName} (${cmd} not found)")
    return
  fi

  currentVersion=$(eval "${versionCommand}" | sed -n "${versionLine}"p | grep -Eo "${versionExtractRegEx}")

  if [ "$(printf '%s\n%s\n%s\n' "${minVersion}" "${currentVersion}" "${maxVersion}" | sort -V | sed -n 2p)" = "${currentVersion}" ]; then
    echo -e "\033[32mThe '${commandName}' version '${currentVersion}' is OK\033[0m"
  else
    echo -e "\033[31mThe '${commandName}' version '${currentVersion}' needs to be in between '${minVersion}' and '${maxVersion}'\033[0m"
    missingTools+=("${commandName} (version ${currentVersion:-unavailable}; required ${minVersion}–${maxVersion})")
  fi
}

# Format: <Tool Name from contribute.md> <Version Command Line> <Version Line Number> <Version Extract RegEx>
checkVersion "Go Language" "go version" 1 "[0-9]\.[0-9]+\.[0-9]+"
checkVersion "GNU Make" "make -version" 1 "[0-9]\.[0-9]+"
checkVersion "Kind" "kind version" 1 "v[0-9]\.[0-9]+\.[0-9]+"
checkVersion "Docker Client" "docker version --format '{{.Client.Version}}'" 1 "[0-9]+\.[0-9]+\.[0-9]+"
checkVersion "Docker Server" "docker version --format '{{.Server.Version}}'" 1 "[0-9]+\.[0-9]+\.[0-9]+"
checkVersion "Kubectl Client" "kubectl version --client" 1 "v[0-9]\.[0-9]+\.[0-9]+"
checkVersion "Kubectl Server" "kubectl version --request-timeout=10s" 3 "v[0-9]\.[0-9]+\.[0-9]+"
checkVersion "Kubebuilder" "kubebuilder version | sed -E 's/.*KubeBuilderVersion:\"([^\"]+)\".*/\\1/'" 1 "[0-9]+\.[0-9]+\.[0-9]+"
checkVersion "Helm" "helm version" 1 "v[0-9]+\.[0-9]+\.[0-9]+"
checkVersion "uv" "uv --version" 1 "[0-9]+\.[0-9]+\.[0-9]+"

if ((${#missingTools[@]} > 0)); then
  echo -e "\n\033[31mThe following tools/checks are missing or invalid:\033[0m"
  printf '  - %s\n' "${missingTools[@]}"
  exit 1
fi

echo -e "\n\033[32mAll required tools are available and have supported versions.\033[0m"
