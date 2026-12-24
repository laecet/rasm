package main

import "os"

// gitRepositoryVars say which repository git works on, whatever directory it
// runs in. Settings and credentials (GIT_CONFIG_*, GIT_SSH_COMMAND) are not
// among them.
var gitRepositoryVars = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY",
	"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE", "GIT_PREFIX"}

// chosenRepository is the repository the user named with GIT_DIR and
// GIT_WORK_TREE, for impact; empty when git is to find it.
var chosenRepository []string

// forgetGitRepository takes the caller's repository out of the environment. A
// git hook sets it, and rasm's and Kustomize's downloads would then check a
// chart out over that repository.
func forgetGitRepository() {
	chosenRepository = nil
	// A hook in a linked worktree sets GIT_DIR alone, which makes any
	// directory pass for the top of the repository.
	both := os.Getenv("GIT_DIR") != "" && os.Getenv("GIT_WORK_TREE") != ""
	for _, name := range gitRepositoryVars {
		if v, set := os.LookupEnv(name); set {
			if both {
				chosenRepository = append(chosenRepository, name+"="+v)
			}
			os.Unsetenv(name)
		}
	}
}
