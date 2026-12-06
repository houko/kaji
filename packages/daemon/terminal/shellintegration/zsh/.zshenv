# Kaji zsh shell integration bootstrap: Kaji points ZDOTDIR here, so restore the user's ZDOTDIR, load their .zshenv, then load the integration.
typeset -g KAJI_SHELL_INTEGRATION_DIR="${${(%):-%N}:A:h}"

if [[ -n "${KAJI_ZSH_ZDOTDIR-}" ]]; then
  export ZDOTDIR="${KAJI_ZSH_ZDOTDIR}"
else
  unset ZDOTDIR
fi
unset KAJI_ZSH_ZDOTDIR

if [[ -n "${ZDOTDIR-}" ]]; then
  if [[ -f "${ZDOTDIR}/.zshenv" ]]; then
    source "${ZDOTDIR}/.zshenv"
  fi
elif [[ -f "${HOME}/.zshenv" ]]; then
  source "${HOME}/.zshenv"
fi

source "${KAJI_SHELL_INTEGRATION_DIR}/kaji-integration.zsh"
