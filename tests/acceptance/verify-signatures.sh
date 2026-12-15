#!/usr/bin/env bash

# Acceptance tests for the trusted host command `just verify-signatures BASE`
# (decision A6, docs/development.md "Commit signatures"). BASE is a full commit
# hash and the target is HEAD. Every commit in BASE..HEAD must pass
# `git verify-commit`; any unsigned, invalid or untrusted commit, an empty
# range, a missing base or a shallow history must fail the command.
#
# Only exit status is asserted. Fixtures are disposable offline repositories
# signed with throwaway SSH keys and an explicit allowed-signers file in a
# temporary directory. No credentials, agents, network or user Git
# configuration are used.

set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

git_vars="$(git rev-parse --local-env-vars)"
while read -r name; do unset "$name"; done <<<"$git_vars"
export HOME="$work" XDG_CONFIG_HOME="$work" XDG_STATE_HOME="$work/state" LC_ALL=C
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export GIT_AUTHOR_NAME=Test GIT_AUTHOR_EMAIL=test@example.invalid
export GIT_COMMITTER_NAME=Test GIT_COMMITTER_EMAIL=test@example.invalid
unset SSH_AUTH_SOCK

total=0
failed=0

# Throwaway keys: "trusted" is listed as an allowed signer, "other" is not.
keys="$work/keys"
mkdir -p "$keys"
for key in trusted other; do
    ssh-keygen -q -t ed25519 -N '' -C "$key" -f "$keys/$key"
done
printf 'test@example.invalid namespaces="git" %s\n' \
    "$(cut -d' ' -f1,2 "$keys/trusted.pub")" >"$keys/allowed_signers"

repos=0

configure() {
    git -C "$1" config gpg.format ssh
    git -C "$1" config gpg.ssh.allowedSignersFile "$keys/allowed_signers"
    git -C "$1" config commit.gpgsign false
}

new_repo() {
    repos=$((repos + 1))
    repo="$work/repo-$repos"
    git init --quiet --template= --initial-branch=work "$repo"
    configure "$repo"
    empty_tree="$(git -C "$repo" hash-object -t tree -w --stdin </dev/null)"
}

# mk KEY MESSAGE [PARENT...]: print a new commit. KEY is trusted, other or -.
mk() {
    local key="$1" message="$2" parent
    shift 2
    local args=()
    [[ "$key" == - ]] || args+=(-c "user.signingkey=$keys/$key")
    args+=(commit-tree "$empty_tree" -m "$message")
    for parent in "$@"; do args+=(-p "$parent"); done
    [[ "$key" == - ]] || args+=(-S)
    git -C "$repo" "${args[@]}"
}

# kind PARENT KIND LABEL: print a commit of the given kind on PARENT.
kind() {
    local parent="$1" kind="$2" label="$3" good bad
    # An empty PARENT creates a root commit: pass no -p at all.
    case "$kind" in
        good) mk trusted "chore: $label" ${parent:+"$parent"} ;;
        unsigned) mk - "chore: $label" ${parent:+"$parent"} ;;
        untrusted) mk other "chore: $label" ${parent:+"$parent"} ;;
        invalid)
            # Valid signature header, altered content.
            good="$(mk trusted "chore: $label original" ${parent:+"$parent"})"
            bad="$(git -C "$repo" cat-file commit "$good")"
            bad="${bad/original/tampered}"
            printf '%s\n' "$bad" | git -C "$repo" hash-object -t commit -w --stdin
            ;;
    esac
}

# chain KIND...: base (BASE_KIND, default good) followed by one commit per KIND.
# Sets $repo, $base and $tip, and checks out the tip on branch work.
chain() {
    local i=0 k
    new_repo
    base="$(kind "" "${BASE_KIND:-good}" base)"
    tip="$base"
    for k in "$@"; do
        i=$((i + 1))
        tip="$(kind "$tip" "$k" "c$i")"
    done
    git -C "$repo" update-ref refs/heads/work "$tip"
}

# verify accept|reject LABEL BASE [DIR]
verify() {
    local expected="$1" label="$2" base_arg="$3" dir="${4:-$repo}" actual=reject out
    total=$((total + 1))
    out="$(just --justfile "$root/justfile" --working-directory "$dir" \
        verify-signatures "$base_arg" 2>&1)" && actual=accept
    if [[ "$actual" != "$expected" ]]; then
        failed=$((failed + 1))
        printf 'FAIL: %s: expected %s, got %s\n%s\n' \
            "$label" "$expected" "$actual" "$out" >&2
    fi
}

# Control: fully signed, trusted range, including a multi-commit range.
chain good
verify accept 'one trusted commit' "$base"
chain good good good
verify accept 'three trusted commits' "$base"

# Only BASE..HEAD is verified: history at or below BASE may be unsigned.
BASE_KIND=unsigned chain good good
verify accept 'unsigned base is outside the range' "$base"

# Bad commits at every position, including below a good tip.
for bad in unsigned untrusted invalid; do
    chain "$bad"
    verify reject "$bad sole commit" "$base"
    chain "$bad" good good
    verify reject "$bad at bottom below good tip" "$base"
    chain good "$bad" good
    verify reject "$bad in middle below good tip" "$base"
    chain good good "$bad"
    verify reject "$bad at tip" "$base"
    chain good "$bad" good "$bad" good
    verify reject "$bad repeated below good tip" "$base"
done

# Mixed failures.
chain unsigned untrusted invalid good
verify reject 'mixed bad commits below good tip' "$base"

# A bad commit reachable only through a merged side branch is in the range.
for bad in unsigned untrusted invalid; do
    chain good
    side="$(kind "$base" "$bad" side)"
    other="$(kind "$base" good main)"
    merge="$(mk trusted 'chore: merge' "$other" "$side")"
    git -C "$repo" update-ref refs/heads/work "$merge"
    verify reject "$bad commit on merged side branch" "$base"
done
chain good
side="$(kind "$base" good side)"
other="$(kind "$base" good main)"
git -C "$repo" update-ref refs/heads/work "$(mk trusted 'chore: merge' "$other" "$side")"
verify accept 'trusted merge with trusted side branch' "$base"

# The target is HEAD, not a branch name or other ref.
chain good good
good_tip="$tip"
bad_tip="$(kind "$tip" unsigned extra)"
git -C "$repo" update-ref refs/heads/other "$bad_tip"
git -C "$repo" symbolic-ref HEAD refs/heads/other
verify reject 'HEAD on bad branch while work is good' "$base"
git -C "$repo" symbolic-ref HEAD refs/heads/work
verify accept 'HEAD on good branch while other is bad' "$base"
git -C "$repo" update-ref --no-deref HEAD "$good_tip"
verify accept 'detached trusted HEAD' "$base"
git -C "$repo" update-ref --no-deref HEAD "$bad_tip"
verify reject 'detached bad HEAD' "$base"

# Empty ranges.
chain good
verify reject 'empty range, BASE is HEAD' "$tip"
chain good good
verify reject 'empty range, BASE is HEAD after history' "$tip"

# Missing, malformed and non-commit bases.
chain good good
absent=0123456789abcdef0123456789abcdef01234567
verify reject 'base object absent' "$absent"
verify reject 'base is all zeros' 0000000000000000000000000000000000000000
verify reject 'base is not hexadecimal' not-a-hash
verify reject 'base is empty string' ''
verify reject 'base is a tree, not a commit' "$empty_tree"
total=$((total + 1))
if just --justfile "$root/justfile" --working-directory "$repo" verify-signatures \
    >/dev/null 2>&1; then
    failed=$((failed + 1))
    echo 'FAIL: missing BASE argument: expected reject, got accept' >&2
fi

# Shallow history fails: base outside it, and even a good range inside it.
chain good good good
clone="$work/clone-$repos"
git clone --quiet --no-local --depth 2 "file://$repo" "$clone"
configure "$clone"
test "$(git -C "$clone" rev-parse --is-shallow-repository)" = true
verify reject 'shallow clone, base absent from history' "$base" "$clone"
verify reject 'shallow clone, good range inside history' \
    "$(git -C "$clone" rev-parse HEAD~1)" "$clone"

# Control: the same history in a full clone passes.
full="$work/full-$repos"
git clone --quiet --no-local "file://$repo" "$full"
configure "$full"
verify accept 'full clone of the same history' "$base" "$full"

printf '%d cases, %d failed\n' "$total" "$failed"
((failed == 0))
