package gitops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/http"
	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
	gossh "golang.org/x/crypto/ssh"

	"github.com/kodemillhq/simple-k8s/internal/kstore"
	"github.com/kodemillhq/simple-k8s/internal/models"
)

var scpLike = regexp.MustCompile(`^[A-Za-z0-9._-]+@[A-Za-z0-9.-]+:[^/].*$|^[A-Za-z0-9._-]+@[A-Za-z0-9.-]+:/.*$`)

var allowLocal = false

// ValidateRepoURL rejects local paths and file:// so a repository entry can
// never be used to read the API host's filesystem.
func ValidateRepoURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("url required")
	}
	if allowLocal { // tests only
		return nil
	}
	if scpLike.MatchString(raw) {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid url: %w", err)
	}
	switch u.Scheme {
	case "https", "http", "ssh":
		if u.Host == "" {
			return errors.New("url has no host")
		}
		return nil
	}
	return fmt.Errorf("unsupported url scheme %q (use https:// or ssh)", u.Scheme)
}

// SecretName is the Secret holding a repository's credentials.
func SecretName(repo string) string { return "repo-" + repo }

// CredSecretName is the Secret holding a saved credential's material.
func CredSecretName(name string) string { return "cred-" + name }

func (e *Engine) authFor(ctx context.Context, spec models.RepoSpec, repoName string) (transport.AuthMethod, error) {
	secretName := SecretName(repoName)
	if spec.Credential != "" {
		c, ok := e.st.Creds.Get(spec.Credential)
		if !ok {
			return nil, fmt.Errorf("saved credential %q no longer exists", spec.Credential)
		}
		secretName = CredSecretName(c.Name)
		spec.Type, spec.Username, spec.InsecureSkipHostKey = c.Spec.Type, c.Spec.Username, c.Spec.InsecureSkipHostKey
	}
	sec, err := e.st.GetSecret(ctx, secretName)
	if err != nil && !kstore.IsNotFound(err) {
		return nil, err
	}
	switch spec.Type {
	case "https":
		if sec["token"] == "" {
			return nil, nil
		}
		user := spec.Username
		if user == "" {
			user = "git" // accepted by GitHub/GitLab/Gitea for tokens
		}
		return &http.BasicAuth{Username: user, Password: sec["token"]}, nil
	case "ssh":
		key := sec["ssh_private_key"]
		if key == "" {
			return nil, errors.New("ssh repository has no private key")
		}
		user := spec.Username
		if user == "" {
			user = "git"
		}
		pk, err := gitssh.NewPublicKeys(user, []byte(key), sec["ssh_passphrase"])
		if err != nil {
			return nil, fmt.Errorf("ssh key: %w", err)
		}
		switch {
		case sec["known_hosts"] != "":
			f, err := os.CreateTemp("", "known_hosts-*")
			if err != nil {
				return nil, err
			}
			defer os.Remove(f.Name())
			_, _ = f.WriteString(sec["known_hosts"])
			f.Close()
			cb, err := gitssh.NewKnownHostsCallback(f.Name())
			if err != nil {
				return nil, fmt.Errorf("known_hosts: %w", err)
			}
			pk.HostKeyCallback = cb
		case spec.InsecureSkipHostKey:
			pk.HostKeyCallback = gossh.InsecureIgnoreHostKey()
		default:
			return nil, errors.New("ssh host key verification: provide known_hosts, or explicitly enable insecure_skip_host_key")
		}
		return pk, nil
	}
	return nil, nil
}

func (e *Engine) repoDir(uid string) string { return filepath.Join(e.dir, uid) }

// openMirror opens (or creates) the bare cache for a repo and fetches.
func (e *Engine) openMirror(ctx context.Context, it kstore.Item[models.RepoSpec]) (*git.Repository, error) {
	if err := ValidateRepoURL(it.Spec.URL); err != nil {
		return nil, err
	}
	auth, err := e.authFor(ctx, it.Spec, it.Name)
	if err != nil {
		return nil, err
	}
	dir := e.repoDir(it.UID)
	repo, err := git.PlainOpen(dir)
	if err != nil {
		if repo, err = git.PlainInit(dir, true); err != nil {
			return nil, err
		}
	}
	rcfg, _ := repo.Config()
	if rcfg.Remotes["origin"] == nil || len(rcfg.Remotes["origin"].URLs) == 0 || rcfg.Remotes["origin"].URLs[0] != it.Spec.URL {
		_ = repo.DeleteRemote("origin")
		if _, err := repo.CreateRemote(&config.RemoteConfig{Name: "origin", URLs: []string{it.Spec.URL}}); err != nil {
			return nil, err
		}
	}
	fctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	err = repo.FetchContext(fctx, &git.FetchOptions{
		RemoteName: "origin",
		RefSpecs: []config.RefSpec{
			"+refs/heads/*:refs/remotes/origin/*",
			"+refs/tags/*:refs/tags/*",
		},
		Auth:  auth,
		Force: true,
		Tags:  git.NoTags,
	})
	if err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
		return nil, fmt.Errorf("fetch: %w", sanitize(err, it.Spec.URL))
	}
	return repo, nil
}

// sanitize makes sure credentials embedded in a URL never leak into errors/status.
func sanitize(err error, rawURL string) error {
	msg := err.Error()
	if u, perr := url.Parse(rawURL); perr == nil && u.User != nil {
		if pw, ok := u.User.Password(); ok && pw != "" {
			msg = strings.ReplaceAll(msg, pw, "***")
		}
	}
	return errors.New(msg)
}

// Resolve turns a branch, tag, or commit into a commit hash. Empty or
// "HEAD" means the remote default branch.
func resolve(repo *git.Repository, rev string) (plumbing.Hash, error) {
	rev = strings.TrimSpace(rev)
	if rev == "" || rev == "HEAD" {
		for _, b := range []string{"main", "master"} {
			if h, err := repo.ResolveRevision(plumbing.Revision("refs/remotes/origin/" + b)); err == nil {
				return *h, nil
			}
		}
		refs, _ := repo.References()
		var first plumbing.Hash
		_ = refs.ForEach(func(r *plumbing.Reference) error {
			if first.IsZero() && r.Name().IsRemote() {
				first = r.Hash()
			}
			return nil
		})
		if !first.IsZero() {
			return first, nil
		}
		return plumbing.ZeroHash, errors.New("repository has no branches")
	}
	for _, cand := range []string{"refs/remotes/origin/" + rev, "refs/tags/" + rev, rev} {
		if h, err := repo.ResolveRevision(plumbing.Revision(cand)); err == nil {
			return *h, nil
		}
	}
	return plumbing.ZeroHash, fmt.Errorf("revision %q not found", rev)
}

// exportTree writes the commit's files to dst. Symlinks are skipped so a
// repository can never point rendering at files outside the checkout.
func exportTree(repo *git.Repository, hash plumbing.Hash, dst string) error {
	commit, err := repo.CommitObject(hash)
	if err != nil {
		return err
	}
	files, err := commit.Files()
	if err != nil {
		return err
	}
	return files.ForEach(func(f *object.File) error {
		if f.Mode == filemode.Symlink || f.Mode == filemode.Submodule {
			return nil
		}
		target := filepath.Join(dst, filepath.FromSlash(f.Name))
		if rel, err := filepath.Rel(dst, target); err != nil || strings.HasPrefix(rel, "..") {
			return fmt.Errorf("unsafe path in repository: %s", f.Name)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		r, err := f.Reader()
		if err != nil {
			return err
		}
		defer r.Close()
		w, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return err
		}
		defer w.Close()
		_, err = io.Copy(w, io.LimitReader(r, 20<<20))
		return err
	})
}

// RepoCheck is the result of a connection test.
type RepoCheck struct {
	OK       bool     `json:"ok"`
	Message  string   `json:"message"`
	Head     string   `json:"head_revision,omitempty"`
	Branches []string `json:"branches"`
	Tags     []string `json:"tags"`
}

// TestRepo does an ls-remote with the stored credentials.
func (e *Engine) TestRepo(ctx context.Context, name string) RepoCheck {
	it, ok := e.st.Repos.Get(name)
	if !ok {
		return RepoCheck{Message: "repository not found"}
	}
	res := e.testRepo(ctx, it)
	st := models.RepoStatus{Connected: res.OK, Message: res.Message, LastChecked: now(), HeadRev: res.Head}
	_ = e.st.Repos.SetStatus(ctx, name, st)
	return res
}

func (e *Engine) testRepo(ctx context.Context, it kstore.Item[models.RepoSpec]) RepoCheck {
	if err := ValidateRepoURL(it.Spec.URL); err != nil {
		return RepoCheck{Message: err.Error()}
	}
	auth, err := e.authFor(ctx, it.Spec, it.Name)
	if err != nil {
		return RepoCheck{Message: err.Error()}
	}
	tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rem := git.NewRemote(nil, &config.RemoteConfig{Name: "origin", URLs: []string{it.Spec.URL}})
	refs, err := rem.ListContext(tctx, &git.ListOptions{Auth: auth})
	if err != nil {
		return RepoCheck{Message: sanitize(err, it.Spec.URL).Error()}
	}
	out := RepoCheck{OK: true, Message: "connected", Branches: []string{}, Tags: []string{}}
	byName := map[plumbing.ReferenceName]plumbing.Hash{}
	var headTarget plumbing.ReferenceName
	for _, r := range refs {
		byName[r.Name()] = r.Hash()
		if r.Name() == plumbing.HEAD && r.Type() == plumbing.SymbolicReference {
			headTarget = r.Target()
		}
	}
	for _, r := range refs {
		switch {
		case r.Name().IsBranch():
			out.Branches = append(out.Branches, r.Name().Short())
		case r.Name().IsTag():
			out.Tags = append(out.Tags, r.Name().Short())
		case r.Name() == plumbing.HEAD:
			out.Head = r.Hash().String()
		}
	}
	if (out.Head == "" || strings.Trim(out.Head, "0") == "") && headTarget != "" {
		out.Head = byName[headTarget].String()
	}
	return out
}

// ValidateSSHKey checks that a private key parses (with its passphrase) so a
// bad key is rejected when saved, not at first sync.
func ValidateSSHKey(key, passphrase string) error {
	_, err := gitssh.NewPublicKeys("git", []byte(key), passphrase)
	if err != nil {
		return fmt.Errorf("invalid SSH private key: %w", err)
	}
	return nil
}
