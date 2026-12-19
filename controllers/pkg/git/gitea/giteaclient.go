/*
Copyright 2023 The Nephio Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package gitea

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"sync"
	"time"

	"code.gitea.io/sdk/gitea"
	"github.com/go-logr/logr"
	"github.com/nephio-project/nephio/controllers/pkg/git"
	gittypes "github.com/nephio-project/nephio/controllers/pkg/git/types"
	"github.com/nephio-project/nephio/controllers/pkg/resource"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/log"
)

var lock = &sync.Mutex{}

type gc struct {
	client      resource.APIPatchingApplicator
	giteaClient *gitea.Client
	l           logr.Logger
}

var singleInstance *gc

func GetClient(ctx context.Context, client resource.APIPatchingApplicator) (git.Client, error) {
	if ctx == nil {
		return nil, fmt.Errorf("failed creating gitea client, value of ctx cannot be nil")
	}

	if client.Client == nil {
		return nil, fmt.Errorf("failed creating gitea client, value of client.Client cannot be nil")
	}
	// check if an instance is created using check-lock-check pattern implementation
	if singleInstance == nil {
		// Create a lock
		lock.Lock()
		defer lock.Unlock()
		// Check instance is still null as another thread of execution may have initialized it before the lock was acquired.
		if singleInstance == nil {
			singleInstance = &gc{client: client}
			log.FromContext(ctx).Info("Gitea Client Instance created now.")
			go singleInstance.Start(ctx)
		} else {
			log.FromContext(ctx).Info("Gitea Client Instance already created.")
		}
	} else {
		log.FromContext(ctx).Info("Gitea Client Instance already created.")
	}
	return singleInstance, nil
}

func (r *gc) Start(ctx context.Context) {
	for {
		select {
		// The context is the one returned by ctrl.SetupSignalHandler().
		// cancel() of this context will trigger <- ctx.Done().
		// The Idea for continuously retrying is for enabling the user to
		// create a secret eventually even after the controllers are started.
		case <-ctx.Done():
			fmt.Printf("controller manager context cancelled: Exit\n")
			return
		default:
			r.l = log.FromContext(ctx)
			//var err error
			time.Sleep(5 * time.Second)

			gitURL, ok := os.LookupEnv("GIT_URL")
			if !ok {
				r.l.Error(fmt.Errorf("git url not defined"), "cannot connect to git server")
				break
			}

			namespace := os.Getenv("POD_NAMESPACE")
			if gitNamespace, ok := os.LookupEnv("GIT_NAMESPACE"); ok {
				namespace = gitNamespace
			}
			secretName := "git-user-secret"
			if gitSecretName, ok := os.LookupEnv("GIT_SECRET_NAME"); ok {
				secretName = gitSecretName
			}

			// get secret that was created when installing gitea
			secret := &corev1.Secret{}
			if err := r.client.Get(ctx, types.NamespacedName{
				Namespace: namespace,
				Name:      secretName,
			},
				secret); err != nil {
				r.l.Error(err, "Cannot get secret, please follow README and create the gitea secret")
				break
			}

			// To create/list tokens we can only use basic authentication using username and password
			giteaClient, err := gitea.NewClient(
				gitURL,
				getClientAuth(secret))
			if err != nil {
				r.l.Error(err, "cannot authenticate to gitea")
				break
			}

			r.giteaClient = giteaClient
			r.l.Info("gitea init done")
			return
		}
	}
}

func getClientAuth(secret *corev1.Secret) gitea.ClientOption {
	return gitea.SetBasicAuth(string(secret.Data["username"]), string(secret.Data["password"]))
}

func (r *gc) IsInitialized() bool {
	return r.giteaClient != nil
}

func (r *gc) Get() any {
	return r.giteaClient
}

func (r *gc) GetMyUserInfo() (*gittypes.User, *gittypes.Response, error) {
	userInfo, resp, err := r.giteaClient.GetMyUserInfo()
	if err != nil {
		return nil, &gittypes.Response{Response: resp.Response}, err
	}
	return &gittypes.User{
		UserName: userInfo.UserName,
	}, &gittypes.Response{Response: resp.Response}, nil
}

func (r *gc) DeleteRepo(owner string, repo string) (*gittypes.Response, error) {
	resp, err := r.giteaClient.DeleteRepo(owner, repo)
	if err != nil {
		return &gittypes.Response{Response: resp.Response}, err
	}
	return &gittypes.Response{Response: resp.Response}, nil
}

func (r *gc) GetRepo(userName string, repoCRName string) (*gittypes.Repository, *gittypes.Response, error) {
	repo, resp, err := r.giteaClient.GetRepo(userName, repoCRName)
	if err != nil {
		return nil, &gittypes.Response{Response: resp.Response}, err
	}
	return &gittypes.Repository{
		CloneURL: repo.CloneURL,
	}, &gittypes.Response{Response: resp.Response}, nil
}

func (r *gc) CreateRepo(createRepoOption gittypes.CreateRepoOption) (*gittypes.Repository, *gittypes.Response, error) {
	repo, resp, err := r.giteaClient.CreateRepo(gitea.CreateRepoOption{
		Name:          createRepoOption.Name,
		Description:   createRepoOption.Description,
		Private:       createRepoOption.Private,
		IssueLabels:   createRepoOption.IssueLabels,
		AutoInit:      createRepoOption.AutoInit,
		Template:      createRepoOption.Template,
		Gitignores:    createRepoOption.Gitignores,
		License:       createRepoOption.License,
		Readme:        createRepoOption.Readme,
		DefaultBranch: createRepoOption.DefaultBranch,
		TrustModel:    gitea.TrustModel(createRepoOption.TrustModel),
	})
	if err != nil {
		return nil, &gittypes.Response{Response: resp.Response}, err
	}
	return &gittypes.Repository{
		CloneURL: repo.CloneURL,
	}, &gittypes.Response{Response: resp.Response}, nil
}

func (r *gc) EditRepo(userName string, repoCRName string, editRepoOption gittypes.EditRepoOption) (*gittypes.Repository, *gittypes.Response, error) {
	repo, resp, err := r.giteaClient.EditRepo(userName, repoCRName, gitea.EditRepoOption{
		Name:        editRepoOption.Name,
		Description: editRepoOption.Description,
		Private:     editRepoOption.Private,
	})
	if err != nil {
		return nil, &gittypes.Response{Response: resp.Response}, err
	}
	return &gittypes.Repository{
		CloneURL: repo.CloneURL,
	}, &gittypes.Response{Response: resp.Response}, nil
}

// wrapResponse survives a nil response, which the SDK returns when it rejects
// the argument before making a request, and on a transport error.
func wrapResponse(resp *gitea.Response) *gittypes.Response {
	if resp == nil {
		return nil
	}
	return &gittypes.Response{Response: resp.Response}
}

// giteaReadsNameAsID reports whether Gitea's token endpoints read name as a
// token ID instead of a name.
//
// Gitea discards the parse error and branches on the value alone, so this has
// to as well: ParseInt answers a range error with a saturated, non-zero
// integer, and a name of twenty digits is read as an id rather than a name.
func giteaReadsNameAsID(name string) bool {
	id, _ := strconv.ParseInt(name, 0, 64)
	return id != 0
}

// DeleteAccessToken deletes a token by name or by ID. The SDK has accepted
// either since Gitea 1.13, so narrowing this to an ID left the reconciler,
// which holds the name, with nothing it could pass.
func (r *gc) DeleteAccessToken(value interface{}) (*gittypes.Response, error) {
	switch v := value.(type) {
	case int64:
	case string:
		// A name Gitea reads as an ID targets whatever holds that ID, so it
		// has to be resolved to the token that carries the name.
		if giteaReadsNameAsID(v) {
			return r.deleteAccessTokenNamed(v)
		}
	default:
		return nil, fmt.Errorf("DeleteAccessToken: value must be a token name or an int64 ID, got %T", value)
	}
	resp, err := r.giteaClient.DeleteAccessToken(value)
	return wrapResponse(resp), err
}

// deleteAccessTokenNamed deletes the token carrying name, for the names Gitea
// would otherwise read as an ID.
func (r *gc) deleteAccessTokenNamed(name string) (*gittypes.Response, error) {
	r.l.Info("resolving a token name the git server would read as an id", "name", name)

	// Walk pages starting at 1 rather than relying on Page: -1 (page=0), which
	// Gitea >= 1.26 treats as page 1 (default 30 tokens).
	tokens, listed, err := r.listAllAccessTokens(0)
	if err != nil {
		// No response: the caller reads a 404 as the token being gone, and a
		// lookup that failed has not established that.
		return nil, fmt.Errorf("finding the ID of token %q: %w", name, err)
	}

	// The whole list is read before anything is deleted: what to do depends on
	// how many tokens carry the name, which the first match does not say.
	var matches []*gitea.AccessToken
	for _, token := range tokens {
		if token == nil {
			return nil, fmt.Errorf("finding the ID of token %q: the server listed a null token", name)
		}
		if token.Name == name {
			matches = append(matches, token)
		}
	}

	if len(matches) > 1 {
		// Gitea's own name path answers 422 here rather than picking one, and
		// deleting one of them would report success while the others remain.
		return nil, fmt.Errorf("finding the ID of token %q: the server listed %d tokens with that name",
			name, len(matches))
	}

	if len(matches) == 1 {
		id := matches[0].ID
		if id <= 0 {
			// Zero goes back out as a name lookup, and a negative id is not one.
			return nil, fmt.Errorf("finding the ID of token %q: the server gave it id %d", name, id)
		}
		resp, err := r.giteaClient.DeleteAccessToken(id)
		return wrapResponse(resp), err
	}

	// Nothing carried the name, which only means the token is gone if the whole
	// list arrived. Gitea reports the row count, and not knowing how many there
	// are is not the same as knowing there is no such name.
	total, counted := totalListed(listed)
	if !counted {
		return nil, fmt.Errorf("finding the ID of token %q: the server did not say how many tokens there are", name)
	}
	if total != len(tokens) {
		return nil, fmt.Errorf("finding the ID of token %q: the server listed %d of %d tokens",
			name, len(tokens), total)
	}

	r.l.Info("no token carries the name, so there is nothing to delete", "name", name)
	return nil, nil
}

// listAllAccessTokens walks pages starting at 1 so token listing works on both
// older Gitea (where page=0 disabled pagination) and Gitea >= 1.26 (where
// page=0 is treated as page 1). The token list endpoint does not emit a Link
// header, so pagination stops when X-Total-Count is reached, a page is empty,
// or a server repeats already-seen tokens.
func (r *gc) listAllAccessTokens(pageSize int) ([]*gitea.AccessToken, *gitea.Response, error) {
	var all []*gitea.AccessToken
	var lastResp *gitea.Response
	seenIDs := make(map[int64]struct{})

	for page := 1; ; page++ {
		batch, resp, err := r.giteaClient.ListAccessTokens(gitea.ListAccessTokensOptions{
			ListOptions: gitea.ListOptions{
				Page:     page,
				PageSize: pageSize,
			},
		})
		if err != nil {
			return nil, resp, err
		}
		lastResp = resp

		if len(batch) == 0 {
			break
		}

		// Guard against a server that ignores the page parameter and repeats
		// page 1 forever while reporting a larger X-Total-Count.
		if page > 1 {
			hasPositiveID := false
			newPositiveID := false
			for _, t := range batch {
				if t != nil && t.ID > 0 {
					hasPositiveID = true
					if _, seen := seenIDs[t.ID]; !seen {
						newPositiveID = true
						break
					}
				}
			}
			if hasPositiveID && !newPositiveID {
				break
			}
		}

		for _, t := range batch {
			if t != nil && t.ID > 0 {
				seenIDs[t.ID] = struct{}{}
			}
		}
		all = append(all, batch...)

		total, counted := totalListed(resp)
		if !counted || len(all) >= total {
			break
		}
	}

	return all, lastResp, nil
}

// totalListed reports how many rows the server says the list has.
func totalListed(resp *gitea.Response) (int, bool) {
	if resp == nil || resp.Response == nil {
		return 0, false
	}
	total, err := strconv.Atoi(resp.Header.Get("X-Total-Count"))
	if err != nil {
		return 0, false
	}
	return total, true
}

func (r *gc) ListAccessTokens(opts gittypes.ListAccessTokensOptions) ([]*gittypes.AccessToken, *gittypes.Response, error) {
	var (
		tokens []*gitea.AccessToken
		resp   *gitea.Response
		err    error
	)
	if opts.Page < 0 {
		tokens, resp, err = r.listAllAccessTokens(opts.PageSize)
	} else {
		giteaOpts := gitea.ListAccessTokensOptions{
			ListOptions: gitea.ListOptions{
				Page:     opts.Page,
				PageSize: opts.PageSize,
			},
		}
		tokens, resp, err = r.giteaClient.ListAccessTokens(giteaOpts)
	}
	if err != nil {
		return nil, wrapResponse(resp), err
	}
	result := make([]*gittypes.AccessToken, 0, len(tokens))
	for _, t := range tokens {
		if t == nil {
			continue
		}
		result = append(result, &gittypes.AccessToken{
			ID:    t.ID,
			Name:  t.Name,
			Token: t.Token,
		})
	}
	return result, wrapResponse(resp), nil
}

func (r *gc) CreateAccessToken(opt gittypes.CreateAccessTokenOption) (*gittypes.AccessToken, *gittypes.Response, error) {
	giteaOpt := gitea.CreateAccessTokenOption{
		Name:   opt.Name,
		Scopes: r.giteaScopesForServer(opt.Scopes),
	}
	token, resp, err := r.giteaClient.CreateAccessToken(giteaOpt)
	if err != nil {
		return nil, wrapResponse(resp), err
	}
	return &gittypes.AccessToken{
		ID:    token.ID,
		Name:  token.Name,
		Token: token.Token,
	}, wrapResponse(resp), nil
}

// giteaScopesForServer maps provider-agnostic token scopes to the scope names
// accepted by the connected Gitea server. Gitea 1.20 replaced legacy scopes
// such as "repo" with fine-grained names like "write:repository" (and >= 1.22.3
// requires at least one scope), whereas Gitea 1.19 rejects the 1.20+ names.
func (r *gc) giteaScopesForServer(scopes []gittypes.AccessTokenScope) []gitea.AccessTokenScope {
	if len(scopes) == 0 {
		return nil
	}
	if r.giteaClient.CheckServerVersionConstraint(">= 1.20.0") == nil {
		return translateScopesForGitea120(scopes)
	}
	res := make([]gitea.AccessTokenScope, 0, len(scopes))
	for _, s := range scopes {
		res = append(res, gitea.AccessTokenScope(s))
	}
	return res
}

func translateScopesForGitea120(scopes []gittypes.AccessTokenScope) []gitea.AccessTokenScope {
	seen := make(map[gitea.AccessTokenScope]struct{}, len(scopes))
	res := make([]gitea.AccessTokenScope, 0, len(scopes))
	add := func(s gitea.AccessTokenScope) {
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			res = append(res, s)
		}
	}

	for _, s := range scopes {
		switch s {
		case gittypes.AccessTokenScopeAll:
			add(gitea.AccessTokenScopeAll)
		case gittypes.AccessTokenScopeRepo,
			gittypes.AccessTokenScopeRepoStatus,
			gittypes.AccessTokenScopeDeleteRepo,
			gittypes.AccessTokenScopeAdminRepoHook,
			gittypes.AccessTokenScopeWriteRepoHook:
			add("write:repository")
		case gittypes.AccessTokenScopeReadRepoHook:
			add("read:repository")
		case gittypes.AccessTokenScopePublicRepo:
			add("public-only")
			add("write:repository")
		case gittypes.AccessTokenScopeAdminOrg,
			gittypes.AccessTokenScopeWriteOrg,
			gittypes.AccessTokenScopeAdminOrgHook:
			add("write:organization")
		case gittypes.AccessTokenScopeReadOrg:
			add("read:organization")
		case gittypes.AccessTokenScopeUser,
			gittypes.AccessTokenScopeUserEmail,
			gittypes.AccessTokenScopeUserFollow,
			gittypes.AccessTokenScopeAdminPublicKey,
			gittypes.AccessTokenScopeWritePublicKey,
			gittypes.AccessTokenScopeAdminGPGKey,
			gittypes.AccessTokenScopeWriteGPGKey,
			gittypes.AccessTokenScopeAdminUserHook,
			gittypes.AccessTokenScopeAdminApplication,
			gittypes.AccessTokenScopeWriteApplication:
			add("write:user")
		case gittypes.AccessTokenScopeReadUser,
			gittypes.AccessTokenScopeReadPublicKey,
			gittypes.AccessTokenScopeReadGPGKey,
			gittypes.AccessTokenScopeReadApplication:
			add("read:user")
		case gittypes.AccessTokenScopeNotification:
			add("write:notification")
		case gittypes.AccessTokenScopePackage,
			gittypes.AccessTokenScopeWritePackage,
			gittypes.AccessTokenScopeDeletePackage:
			add("write:package")
		case gittypes.AccessTokenScopeReadPackage:
			add("read:package")
		case gittypes.AccessTokenScopeSudo:
			add("write:admin")
		default:
			add(gitea.AccessTokenScope(s))
		}
	}
	return res
}
