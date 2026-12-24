// semantic-release decides the version from conventional commits; GoReleaser
// builds the binaries; then the tag is pushed and a GitHub release made with
// them. It runs in the release job of .github/workflows/ci.yml.
//
// Tags are v-prefixed: Go module resolution
// (`go install github.com/laecet/rasm/v2/cmd/rasm@v2.3.4`) needs it.

const types = [
  {type: 'feat', section: 'Features'},
  {type: 'fix', section: 'Bug Fixes'},
  {type: 'perf', section: 'Performance Improvements'},
  {type: 'revert', section: 'Reverts'},
  {type: 'refactor', section: 'Code Refactoring'},
  {type: 'docs', section: 'Documentation'},
  {type: 'style', section: 'Styles'},
  {type: 'chore', section: 'Miscellaneous Chores'},
  {type: 'test', section: 'Tests'},
  {type: 'build', section: 'Build System'},
  {type: 'ci', section: 'Continuous Integration'},
];

module.exports = {
  branches: ['main'],
  tagFormat: 'v${version}',
  plugins: [
    [
      '@semantic-release/commit-analyzer',
      {
        preset: 'conventionalcommits',
        // Every commit on main ships: breaking -> major, feat -> minor, the
        // rest -> patch.
        releaseRules: [
          {breaking: true, release: 'major'},
          {type: 'feat', release: 'minor'},
          {release: 'patch'},
        ],
      },
    ],
    [
      '@semantic-release/release-notes-generator',
      {
        preset: 'conventionalcommits',
        presetConfig: {types},
        writerOpts: {groupBy: 'type', commitGroupsSort: 'title', commitsSort: 'header'},
      },
    ],
    [
      '@semantic-release/exec',
      {
        verifyConditionsCmd: 'goreleaser check',
        // In prepare, before the tag: a failed build then leaves no tag, and
        // the next run releases the same version again. GoReleaser's validation
        // wants the tag to exist already, so it is skipped.
        prepareCmd: 'GORELEASER_CURRENT_TAG=${nextRelease.gitTag} goreleaser release --clean --skip=validate',
      },
    ],
    [
      '@semantic-release/github',
      {
        assets: ['dist/*.tar.gz', 'dist/checksums.txt'],
        // No comments or labels on issues: the job may only write contents.
        successCommentCondition: false,
        failCommentCondition: false,
        releasedLabels: false,
      },
    ],
  ],
};
