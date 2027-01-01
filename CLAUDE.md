# PC Cleaner

## "push all"

When the user says "push all", do every step, using `but`:

1. Commit all changes on a branch.
2. Push the branch and open a pull request.
3. Merge it into `main` with `but merge <branch> --ff-only --yes`. Do not use the GitHub merge button or `gh pr merge`: they can record another email.
4. Delete the branch locally and on GitHub, and finish on a clean, up-to-date `main`.

The author and committer of every new commit must be `Silvio Vallorani <silvio.vallorani.dev@gmail.com>`, with no other email. Only exception: Claude Code may appear as coauthor in a `Co-Authored-By` trailer.

For the new commits (not the initial `77e0ba0`, which GitHub committed), check `git log --format='%an <%ae> | %cn <%ce>'` before pushing and again on `main` after merging. If the fast-forward is refused or another identity appears, stop and tell the user.
