#!/usr/bin/env bash
# Usage: ./bootstrap.sh
# Asks for the project details, then follows "Creare il progetto" in README.md.
set -euo pipefail

die() { printf 'Errore: %s\n' "$*" >&2; exit 1; }

# ask VARIABLE QUESTION DEFAULT REGEX: repeats until the answer matches REGEX
ask() {
  local answer
  while true; do
    read -erp "$2${3:+ [$3]}: " answer || die "risposta mancante, nessun progetto creato."
    answer=${answer:-$3}
    [[ $answer =~ $4 ]] && break
    echo "Risposta non valida, riprova." >&2
  done
  printf -v "$1" '%s' "$answer"
}

for tool in git gh but; do
  command -v "$tool" >/dev/null || die "manca $tool. Segui \"Preparazione, una volta sola\" nel README."
done
gh auth status --hostname github.com >/dev/null 2>&1 || die "accedi a GitHub con: gh auth login"

echo "Il repository può essere già su GitHub, oppure lo crea questo script."
ask url "Link del repository (https://github.com/utente/nome)" "" \
  '^(https://github\.com/|git@github\.com:)[A-Za-z0-9-]+/[A-Za-z0-9._-]+/?$'
url=${url%/}
url=${url%.git}
slug=${url#https://github.com/}
slug=${slug#git@github.com:}
repo=${slug#*/}
[[ -n $repo && $repo != . && $repo != .. ]] || die "nome del repository non valido."
url=$url.git

# state: new (to create), empty, or existing (already has commits)
if is_empty=$(gh repo view "$slug" --json isEmpty --jq .isEmpty 2>&1); then
  state=existing
  if [[ $is_empty == true ]]; then state=empty; fi
elif [[ $is_empty == *"Could not resolve to a Repository"* ]]; then
  state=new
else
  die "GitHub non risponde come previsto: $is_empty"
fi

visibility=
title=
case $state in
  new)
    echo "$slug non esiste, o il tuo accesso gh non lo vede: verrà creato."
    ask visibility "Visibilità (private/public)" private '^(private|public)$' ;;
  empty) echo "$slug esiste ed è vuoto." ;;
  existing) echo "$slug contiene già dei commit: verrà clonato così com'è." ;;
esac
if [[ $state != existing ]]; then ask title "Titolo del progetto" "$repo" '[^[:space:]]'; fi

ask dir "Cartella locale" "$HOME/projects/$repo" '[^[:space:]]'
dir=${dir/#\~\//$HOME/}
[[ $dir == /* ]] || dir=$PWD/$dir
if [[ -e $dir ]]; then
  [[ -d $dir && -z $(ls -A "$dir") ]] || die "$dir esiste e non è una cartella vuota."
fi
parent=$dir
while [[ ! -d $parent ]]; do parent=$(dirname "$parent"); done
if outer=$(git -C "$parent" rev-parse --show-toplevel 2>/dev/null); then
  die "$dir è dentro un altro repository ($outer). Scegli una cartella fuori."
fi
if [[ $dir == /mnt/[a-z]/* ]]; then echo "Attenzione: sotto /mnt git è lento in WSL."; fi

ask name "Nome del committer git" "$(git config --global user.name || true)" '^[^<>]*[^<>[:space:]][^<>]*$'
ask email "E-mail del committer git" "$(git config --global user.email || true)" '^[^@<>[:space:]]+@[^@<>[:space:]]+$'

cat <<EOF

Repository: $slug${visibility:+ (da creare, $visibility)}
Cartella:   $dir
Committer:  $name <$email>
EOF
ask confirm "Procedo? (s/n)" "" '^[sSnN]$'
[[ $confirm == [sS] ]] || { echo "Annullato, nessuna modifica."; exit 0; }

trap 'echo "Interrotto. Controlla $slug su GitHub e $dir. Per riprovare, prima elimina la cartella se esiste." >&2' ERR

if [[ $state == new ]]; then gh repo create "$slug" "--$visibility"; fi
mkdir -p "$(dirname "$dir")"
git clone "$url" "$dir"
cd "$dir"
# Local config: other projects keep their own identity
git config --local user.name "$name"
git config --local user.email "$email"

if [[ $state != existing ]]; then
  git symbolic-ref HEAD refs/heads/main
  printf '# %s\n' "$title" > README.md
  git add README.md
  git commit -m "Initial commit"
  git push -u origin main
fi
but config target "origin/$(git symbolic-ref --short HEAD)"

printf '\nProgetto pronto. Per iniziare:\n  cd %q && cicoria\n' "$dir"
