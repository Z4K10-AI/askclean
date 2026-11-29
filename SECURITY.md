# Security policy

askclean deletes and moves files on people's computers, so we take
security and data-safety bugs seriously.

## Reporting a problem

Please **do not** open a public issue for a security problem.

Report it privately through GitHub instead:

1. Go to <https://github.com/Z4K10-AI/askclean/security/advisories/new>
   (or the repository's **Security** tab, then **Report a vulnerability**).
2. Describe the problem, the askclean version (`askclean version`), your
   operating system, and the steps to reproduce it. A proof of concept
   helps, but please test it only on your own machine and throw-away data.

askclean is maintained by volunteers. We will acknowledge your report as
soon as we can, keep you updated while we work on a fix, and credit you in
the release notes unless you would rather stay anonymous. Please give us a
reasonable amount of time to release a fix before you share details
publicly.

## Checking a download

Every release lists the SHA-256 of each file in `checksums.txt`, which both
install scripts check before installing anything. Each release file also
has a signed build provenance attestation, made by GitHub for the release
workflow run that built it:

```sh
gh attestation verify askclean_1.2.3_linux_amd64.tar.gz --repo Z4K10-AI/askclean
```

Releases are reproducible, so a release can also be checked by rebuilding
it from its tag (see
[CONTRIBUTING.md](CONTRIBUTING.md#checking-a-release-by-rebuilding-it)).
Releases are built with the newest patch release of their Go version, and
`govulncheck` must pass before anything is published. The one exception is
the Mac programs: they are built with Go 1.24.13, the last Go that runs on
macOS 11 Big Sur, which gets no more security fixes. govulncheck finds two
Go 1.24.13 issues that askclean's code can reach, both reviewed and
accepted: GO-2026-6088 (`encoding/xml`; askclean only reads an iPhone
backup's `Info.plist`, at most 1 MB, and the output of macOS's own
`/usr/sbin/diskutil`, both during a read-only scan) and
GO-2026-4869 (`archive/tar`; askclean only reads back the archive it just
wrote, and a failure keeps the original). Any other issue stops the
release.

## Supported versions

Security fixes go into the latest release. Please check that the problem
still exists there before reporting it.

## What counts as a security problem

Anything that breaks askclean's safety promises (see
[docs/DESIGN.md](docs/DESIGN.md#safety-rules-non-negotiable-every-package-must-respect-them)),
for example:

- deleting, moving or changing anything without the person's explicit
  confirmation, or acting on something they did not mark;
- deleting permanently when the person asked for the Trash, including a
  silent fallback when the Trash fails;
- getting past protected paths (system folders, the home folder itself,
  credentials such as `~/.ssh`, or the person's protected list);
- following a symbolic link, junction or similar so that something outside
  the marked item is measured, copied or deleted, including races where a
  path is swapped between the check and the action;
- a move that reports success even though the copy is incomplete or
  different, or that offers to delete the original without full
  verification;
- path tricks (`..`, unusual characters, very long or Unicode-confusable
  names) that make askclean act on a different file than the one shown;
- the install scripts (`install.sh`, `install.ps1`) installing a file
  whose checksum was not verified, downloading over anything but HTTPS,
  using elevated rights, writing outside the install folder, or advising
  the person to delete anything but what they installed;
- askclean making any network connection (it should never make one);
- tampering with the release process or published files.

## Out of scope

- Deleting something the person reviewed and confirmed. That is askclean
  working as intended, though we welcome reports of explanations that are
  wrong or misleading. Please open a normal issue for those.
- Problems that need an attacker to already control the person's account
  or computer.
- Bugs in the operating system, the Trash / Recycle Bin implementation, or
  third-party apps, unless askclean uses them in an unsafe way.
