# Working on Lolo

Use the directory ownership table in `README.md` when adding a feature. Put each IRC action in its own file, and each AI feature in its own package. Keep entry points limited to configuration and wiring.

Treat `contracts/v1/` as the interface between processes. Keep the service modules independently buildable with `GOWORK=off`. A worker release must support the contract used by the gateway that is already running.

Keep the gateway and dashboard independent of worker packages. Run `go mod tidy` in the owning module when its imports change.

For channel conversations, expose capabilities through permission-scoped tool definitions. Let the model interpret the mention and choose the tools, their arguments and the next step after each result. Keep example phrasings in tests and documentation. The gateway enforces identity, privacy, permissions, delivery limits and IRC protocol state.

Keep task recipes, phrase matching for intent, and canned conversational answers out of production code. Describe each tool’s inputs, outputs and actual capabilities. When a lookup fails, fix the missing capability and replay it through the normal channel path.

When adding, changing, or removing a bot feature, update the public source snapshot in the same change so Lolo can explain the implementation it runs. Review each new or changed file in full for secrets and private details before including it. Follow the manifest, regeneration, and verification steps in `README.md`.

When a feature changes the tool activity, events, or outcomes recorded for a request, verify that `task_activity` still reports them accurately in the originating channel. Update its public fields and tests as needed. Keep raw logs, commands, arguments, output, and credentials private.

## Maintaining the public repository

When a change affects what people can install, configure or ask Lolo to do, update the README, operator guide and examples in the same commit as the change. Check the documented steps against the build or package that users will run.

Commit and push completed, verified work to the public repository at https://github.com/mathisen99/Lolo. Keep existing commits so published source links continue to work. A push to main does not require a GitHub Release. Cut a release when a new distribution is intended. At that point tag the tested commit, rebuild the packages from that tag’s source, and publish the matching packages, checksums and installation notes together.
