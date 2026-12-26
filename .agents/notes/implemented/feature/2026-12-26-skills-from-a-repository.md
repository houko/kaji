# Agent Note: Skills from a repository

Status: implemented

## Problem

Kaji installed the skills it comes with and showed those it found, but a skill somebody else published had to be cloned and copied into the folder of each agent by hand. A skill is text that sessions follow and scripts they run, so it matters what is in it, and a copied folder does not say where it came from or what changed there since.

## Decision

- **Look, then install.** Settings > Profiles & Skills and `kaji skill add` take `owner/repo`, with a folder of it or not, the page of a folder on GitHub, or any address git understands, and show every file of the skills found there. Nothing is installed before that, and the command asks unless it gets `--yes`.
- **What people copy from skills.sh works too**: the page of a skill, `owner/repo@skill`, and the whole `npx skills add` command. Kaji only takes the repository and the name of the skill out of it, shows that skill alone, and asks skills.sh for nothing.
- **Exactly the commit that was shown is installed**, whatever the branch has by then. The list of installed skills keeps the repository, the folder and the commit. Looking again says which files changed since, and installing again updates.
- **Nothing in the repository runs.** The daemon fetches the one commit into a temporary bare repository and reads its files from `git archive`, so there is no checkout, no hook and no submodule. `git archive` would run the filters of the user's git that the attributes of a repository ask for, and git-lfs then downloads from where the repository says; it runs without the user's and the system's settings, so no filter is defined and the pointer of git-lfs is shown as the text it is. Links are left out. The scripts of a skill can be run by sessions later, so the review marks them.
- **What a reader would not see is written out**: control and format characters, the Unicode tags and variation selectors that can spell hidden text, and a carriage return in the middle of a line, with which a terminal writes over what stood there, appear as `<U+200B>` in the review. The installed file is the original. Names are shown the same way, and one that this changes is refused.
- **Names that differ in case only are one name**, as on the disks of macOS and Windows: for the skills of the repository, for those Kaji comes with, for the installed ones, and for the files and folders of a skill.
- Skills go into the same folders as Kaji's own, with the same record of installed files and the same backup, so an installation that fails leaves things as they were. A name that Kaji's own skills or a skill from elsewhere has is refused, and so is an update of a skill that was changed on the host. Files somebody added to it stay, and when the repository brings a file of the same name with other content, the update is refused too.
- An address with a login in it is refused, because it would be kept and shown. git on the host signs in with what it is set up with, and on GitHub with Kaji's own sign-in where that is refused.

## Alternatives considered

- **A directory of skills to search**: it would tell what is popular, not what is in a skill, and anybody can publish there.
- **Following a branch by itself**: a skill would change under running sessions without anybody having read it.
- **The `skills` command of npm**: it needs Node on the host and copies without showing or recording the commit.
- **A clone that stays on the host**: a checkout of whole repositories for a few text files, and links and hooks to think about.

## Consequences

- A repository of more than 64 MB in one commit cannot be read, nor a skill of more than 20 MB or 500 files, or with a SKILL.md of more than 1 MB. The sizes are checked before a file is read, since a few packed bytes can stand for gigabytes. A file that is no text or longer than 64 KB is listed but not shown.
- The server has to give out a commit by its ID. GitHub, GitLab and git itself do.
- A branch with a slash in its name has to be given with `--ref`, since the page of a folder does not say where the name ends.
- Removing a skill deletes its folders with whatever was added to them.

## Verification

`TestSkillsFromARepository` goes through review, installation, an update, a changed file, a name that is taken and the removal with a real repository, which also has a link, a name that leads elsewhere and hidden text. `TestReviewReadsNoFileBeyondItsLimit`, `TestReviewShowsHiddenText`, `TestReviewShowsNoNameAsItIsWritten`, `TestNamesThatDifferInCaseAreOne`, `TestUpdateKeepsAFileSomebodyAdded` and `TestSnapshotRunsNoFilter` cover what a repository could mislead with. `TestPastedSkills`, `TestReviewShowsTheNamedSkill`, `TestParseSkillSource`, `TestSnapshotRefusesWhatIsNoRevision` and `TestCLIInstallsSkillsFromARepository` cover the addresses and the command, `TestKajiSkillsFromRepository` the settings.
