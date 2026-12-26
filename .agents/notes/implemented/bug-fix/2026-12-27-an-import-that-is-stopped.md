# Agent Note: An import that is stopped

Status: implemented

## Problem

`kaji daemon import` unpacks the file into the home directory, checks it and then asks whether to replace the data. Somebody who pressed Ctrl+C at that question left everything of the other computer there in the clear, its database and the key of its saved secrets, in a hidden folder that nothing ever removed. A stopped export left its copy of the database in the same way. Ctrl+C in the moment the folders change places could leave the daemon without its data.

A script of a bot also lost its permission to run on the way to the other computer.

## Decision

Export and Open take a context. The commands end it on Ctrl+C or a request to terminate, so both return early and remove what they unpacked; the question counts as answered with no. Once the import is confirmed it runs to its end. A second Ctrl+C ends an export at once, since the copy of a large database cannot be stopped.

A process that is killed cannot clean up, so the next import removes every folder of an earlier one, which is safe because it holds the lock of the home directory. An export has no such lock and removes only folders older than a day.

Of a file's permissions the archive keeps the one of the owner to run it. Older versions of Kaji read such a file as before.

## Alternatives considered

- **Ask before unpacking**: the date and version in the question come out of the encrypted file, and a file that turns out to be damaged after the yes is worse than one that is refused before it.
- **Unpack into the temporary directory of the system**: it can be on another disk, where the change of places is no longer one step, and it is the wrong place for keys.

## Consequences

An import that is killed between its question and the next import leaves its folder until then.

## Verification required

`TestCLIImportStoppedAtTheQuestion` sends the interrupt while the command asks. `TestStoppedHalfWay`, `TestLeftoversOfAKilledProcess`, `TestScriptsOfABotStayExecutable` and `TestFailedImportPutsEverythingBack` cover the package; the last one shows that an import that fails after the database has moved puts everything back, which held before too.
