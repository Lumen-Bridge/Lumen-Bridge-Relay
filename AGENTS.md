# Agent rules

These rules apply to every coding agent working in this repository.

## Git identity

- Before committing, run `tools/setup_git_identity.sh`.
- The commit author must be the GitHub account that actually pushed the work.
- Never set `user.name` / `user.email` to another person's identity.
- Do not commit as `Meis100n` unless you are authenticated as `Meis100n`.
- For joint work keep your own author and add a trailer:

  ```text
  Co-authored-by: Meis100n <Meis100n@users.noreply.github.com>
  ```

## Credentials

- Never use another person's GitHub token, PAT, SSH key or password.
- Release workflows must use the repository `GITHUB_TOKEN`, not a personal PAT.
- Do not put tokens, passwords, private keys, local home paths or real server
  addresses into source files, docs, tests or commit messages.

## Releases

- Relay release tags are created in this repository after tests pass and release notes exist.
- Releases are published by GitHub Actions; the release author is
  `github-actions[bot]`, which is expected.
