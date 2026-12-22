# Agent guidance

- Treat `docs/PLAN.md` as the source of truth for scope, implementation order, and gates.
- Complete one implementation step at a time; do not begin the next step until the current gate passes.
- Add or update tests before implementing behavior, and run `make ci` for each step.
- Keep secrets and personal data out of source, tests, and fixtures.