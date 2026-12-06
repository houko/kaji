# Kaji zsh shell integration: OSC 633 command markers (VS Code's A/B/C/D), the window title (OSC 2: the directory at the prompt, the command while it runs) and the working directory (OSC 7).
if [[ -n "${_KAJI_ZSH_INTEGRATION_LOADED-}" ]]; then
  return
fi
typeset -g _KAJI_ZSH_INTEGRATION_LOADED=1

autoload -Uz add-zsh-hook

typeset -g _KAJI_ZSH_COMMAND_ACTIVE=0

function _kaji_osc633() {
  printf '\e]633;%s\a' "$1"
}

function _kaji_osc7() {
  local dir="${PWD//\%/%25}"
  dir="${dir// /%20}"
  printf '\e]7;file://%s%s\a' "${HOST}" "${dir}"
}

function _kaji_precmd() {
  local command_status=$?
  if [[ "$_KAJI_ZSH_COMMAND_ACTIVE" == "1" ]]; then
    _kaji_osc633 "D;${command_status}"
    _KAJI_ZSH_COMMAND_ACTIVE=0
  fi
  _kaji_osc7
  printf '\e]2;%s\a' "${PWD/#$HOME/~}"
  _kaji_osc633 "A"
}

function _kaji_preexec() {
  _KAJI_ZSH_COMMAND_ACTIVE=1
  _kaji_osc633 "B"
  _kaji_osc633 "C"
  printf '\e]2;%s\a' "$1"
}

add-zsh-hook precmd _kaji_precmd
add-zsh-hook preexec _kaji_preexec
