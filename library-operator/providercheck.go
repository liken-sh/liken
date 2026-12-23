package main

// providercheck.go holds the one call the operator makes against each
// MetadataProvider, the Ready condition it writes from the answer,
// and the resolution of a Library's ordered sources to the provider that
// serves a fact.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/memo"
)

// The one call each provider answers for the check: the path, and how the key
// travels on it. A provider that takes no key authorizes nothing. The call is
// the cheapest read each provider serves, and providercadence.go says how
// seldom it goes out.
type providerReach struct {
	path      string
	authorize func(*http.Request, string)
	// Whether the body of a 401 says the key has spent the calls its
	// allowance gives, for a provider that answers a spent key and a bad key
	// with the same status. It is nil for a provider whose 401 means only a
	// bad key.
	limitReached func(body []byte) bool
}

// The call every PeerTube instance answers with no account. It is the
// cheapest read an instance serves, so the check costs one small request.
const peertubeCheckPath = "/api/v1/config"

// The search the trailer fact uses, asked for no rows at all, so the check
// reads that the collection answers and carries no result back.
const archiveCheckPath = archiveSearchPath +
	"?q=collection%3A" + archiveCollection + "&rows=0&output=json"

// A key that travels as a query parameter, in the shape the check calls an
// authorization in.
func authorizeParameter(name string) func(*http.Request, string) {
	return func(request *http.Request, key string) {
		queryKey(name, key)(request)
	}
}

// The check must not hold a pass open.
const providerCheckTimeout = 10 * time.Second

// Every provider the pass read, keyed the way the report desk keys a Library,
// with the verdict this pass wrote on each.
type providerSet map[string]*MetadataProvider

// The provider a Library's sources resolve to for one fact: the first
// named provider that exists, is Ready, and lists the fact.
func (s providerSet) serving(namespace string, sources []string, fact string) *MetadataProvider {
	for _, name := range sources {
		provider, held := s[libraryKey(namespace, name)]
		if held && provider.ready() && provider.serves(fact) {
			return provider
		}
	}
	return nil
}

// Whether every source this Library names has a verdict. A provider the pass
// has listed but not checked yet reaches a Job as no block at all, and that
// Job answers a refresh entry with a partial source list and closes it, so the
// pass stands no Job of this Library until every verdict is written. A
// provider the check refused has its verdict and blocks nothing. A name that
// no MetadataProvider answers blocks nothing either, because no pass will ever
// write a verdict on an object that does not exist.
func (s providerSet) everySourceChecked(namespace string, sources []string) bool {
	for _, name := range sources {
		if provider, held := s[libraryKey(namespace, name)]; held && !provider.checked() {
			return false
		}
	}
	return true
}

// A group of facts resolves to the first provider that serves any one of
// them, which is what stands the container that runs the group.
func (s providerSet) servingAny(namespace string, sources, facts []string) *MetadataProvider {
	for _, fact := range facts {
		if provider := s.serving(namespace, sources, fact); provider != nil {
			return provider
		}
	}
	return nil
}

// What one check learned, or an empty reason for an answer that says nothing
// about the account.
type providerVerdict struct {
	reason  string
	message string
	// What the check of a datasets block read, the headers of each file, and
	// the verdict on the cache of a block that keeps one. Every other block
	// leaves both empty.
	datasets []IMDbDataset
	cached   *Condition
}

// The pass checks every provider once and answers with the set the Libraries
// are reconciled against. A check that fails is reported, and the provider
// keeps the verdict it carried.
func (o *operator) checkProviders(ctx context.Context, providers []MetadataProvider, now time.Time) providerSet {
	set := providerSet{}
	for index := range providers {
		provider := &providers[index]
		set[libraryKey(provider.Metadata.Namespace, provider.Metadata.Name)] = provider
		started := time.Now()
		err := o.checkProvider(ctx, provider, now)
		o.metrics.observeReconcile(kindMetadataProvider, time.Since(started), err)
		if err != nil {
			fmt.Fprintf(os.Stderr, "checking the metadata provider %s/%s: %v\n",
				provider.Metadata.Namespace, provider.Metadata.Name, err)
		}
	}
	return set
}

// An empty verdict leaves the last condition standing. A pass that does not
// call the provider returns one, and so does a Secret the API server would
// not serve.
func (o *operator) checkProvider(ctx context.Context, provider *MetadataProvider, now time.Time) error {
	verdict, at, err := o.reachProvider(ctx, provider, now)
	if verdict.reason == "" {
		return err
	}
	return o.writeProviderVerdict(ctx, provider, verdict, at)
}

// writeProviderVerdict writes one verdict onto the provider's status.
func (o *operator) writeProviderVerdict(ctx context.Context, provider *MetadataProvider, verdict providerVerdict, at time.Time) error {
	// A write that another writer's change refused with a 409 reads the
	// provider again, derives the status from the fresh copy, and writes
	// once more (memo.SettleStatus).
	var before []Condition
	written, err := memo.SettleStatus(o.client.WithContext(ctx), o.versions.providers,
		metadataProviderPath(provider.Metadata.Namespace, provider.Metadata.Name), provider,
		func(held *MetadataProvider) bool {
			desired := deriveProviderStatus(held, verdict, at)
			if same, err := sameStatus(held.Status, desired); err == nil && same {
				return false
			}
			before = held.Status.Conditions
			held.Status = desired
			return true
		})
	if written {
		postTransitions(o.recorder, metadataProviderReference(provider), before, provider.Status.Conditions)
	}
	// A provider deleted during the pass has no status left to write.
	if errors.Is(err, apiclient.ErrNotFound) {
		o.forgetProviderCall(provider)
		return nil
	}
	// A write that failed leaves the note unwritten, and the next pass
	// writes the noted verdict again with no call. The Jobs of every Library
	// that names this provider wait for a verdict, so the verdict must reach
	// the API server, and a call on every pass would spend the provider's
	// allowance while the writes fail.
	if err == nil {
		o.noteProviderWritten(provider)
	}
	return err
}

// The whole status of one provider from its verdict alone. The refusal time
// stands until another refusal replaces it, so a person reads when the key
// last failed even after it works again. The facts are what the provider
// serves right now, so a provider that is not Ready reports none, and the
// list reads as what this provider can be asked for today.
func deriveProviderStatus(provider *MetadataProvider, verdict providerVerdict, now time.Time) MetadataProviderStatus {
	status := MetadataProviderStatus{
		LastRefusal: provider.Status.LastRefusal,
		Provider:    provider.block(),
	}
	if verdict.reason == reasonRefused {
		status.LastRefusal = now
	}
	condition := Condition{
		Type:               conditionReady,
		Status:             ConditionFalse,
		ObservedGeneration: provider.Metadata.Generation,
		Reason:             verdict.reason,
		Message:            verdict.message,
	}
	if verdict.reason == reasonReachable {
		condition.Status = ConditionTrue
		status.Facts = provider.servedFacts()
	}
	status.Conditions = SetCondition(slices.Clone(provider.Status.Conditions), condition, now)
	deriveDatasetStatus(&status, provider, verdict, now)
	return status
}

// What each answer means. 200 is the account working, 401 is the provider
// refusing the key, no HTTP answer at all is Unreachable, and every other
// status is Unavailable. A 401 whose body says the key has spent its calls
// is LimitReached, for a provider that answers both with 401. A provider
// that is down says nothing about the account, and the check still writes
// a verdict, because every Job of a Library that names this provider waits
// for one.
//
// The pass decides from the MetadataProvider alone whether a call is due,
// and reads the Secret only for a call that goes out. The operator needs
// the key only for this call: the Jobs and the Jellyfin pod take it through
// a secretKeyRef that the kubelet resolves. A key edited only in its
// Secret is therefore read at the next call that is due: within five
// minutes when the last verdict was Refused or NoSecret, and within the
// hour when it was Reachable or LimitReached.
//
// The time it answers is when the verdict was earned. A pass that is not due
// answers the noted verdict of a call whose write failed, with that call's
// time, and an empty verdict otherwise.
func (o *operator) reachProvider(ctx context.Context, provider *MetadataProvider, now time.Time) (providerVerdict, time.Time, error) {
	block := provider.block()
	if block == "" {
		return providerVerdict{reason: reasonNoSecret,
			message: "the provider names no block"}, now, nil
	}
	if !o.providerCallDue(provider, now) {
		if last, _ := o.providerCallNote(provider); !last.written {
			return last.verdict, last.at, nil
		}
		return providerVerdict{}, now, nil
	}
	// A provider that takes no key skips the Secret, because TVmaze serves its
	// free tier to anyone. A Secret the API server would not serve notes no
	// call, so the next pass reads it again.
	key, verdict, err := o.providerKey(ctx, provider)
	if err != nil {
		return verdict, now, err
	}
	if verdict.reason == "" {
		verdict = o.callProvider(ctx, provider, key)
	}
	o.noteProviderCall(provider, now, verdict)
	return verdict, now, nil
}

// The one call to the provider and the verdict its answer earns.
func (o *operator) callProvider(ctx context.Context, provider *MetadataProvider, key string) providerVerdict {
	block := provider.block()
	if blockOf(block).datasets {
		return o.checkDatasets(ctx, provider)
	}
	verdict := o.reachAnswer(ctx, provider, key)
	if blockOf(block).cache != "" {
		cached := o.standDatasetsCache(ctx, provider)
		verdict.cached = &cached
	}
	return verdict
}

func (o *operator) reachAnswer(ctx context.Context, provider *MetadataProvider, key string) providerVerdict {
	block := provider.block()
	status, body, err := o.askProvider(ctx, provider, key)
	if err != nil {
		return providerVerdict{reason: reasonUnreachable, message: err.Error()}
	}
	switch status {
	case http.StatusOK:
		return providerVerdict{reason: reasonReachable,
			message: "the provider answered the check call"}
	case http.StatusUnauthorized:
		if limited := blockOf(block).reach.limitReached; limited != nil && limited(body) {
			return providerVerdict{reason: reasonLimitReached,
				message: withProviderWords("the key of "+block+
					" has spent the calls its allowance gives, and the provider serves it again when the allowance resets",
					body, key)}
		}
		return providerVerdict{reason: reasonRefused,
			message: withProviderWords("the provider refused the key of "+block, body, key)}
	}
	return providerVerdict{reason: reasonUnavailable,
		message: fmt.Sprintf("the provider answered %d", status)}
}

// The key of one provider, out of the Secret its block names. An empty key
// and an empty verdict together are a provider that needs none.
func (o *operator) providerKey(ctx context.Context, provider *MetadataProvider) (string, providerVerdict, error) {
	reference := provider.secretRef()
	if reference == nil {
		return "", providerVerdict{}, nil
	}
	secret, err := GetSecret(ctx, o.client, provider.Metadata.Namespace, reference.Name)
	if errors.Is(err, apiclient.ErrNotFound) {
		return "", providerVerdict{reason: reasonNoSecret,
			message: fmt.Sprintf("the Secret %s does not exist in namespace %s",
				reference.Name, provider.Metadata.Namespace)}, nil
	}
	if err != nil {
		return "", providerVerdict{}, err
	}
	key := string(secret.Data[reference.secretKey()])
	if key == "" {
		return "", providerVerdict{reason: reasonNoSecret,
			message: fmt.Sprintf("the Secret %s holds no %s", reference.Name, reference.secretKey())}, nil
	}
	return key, providerVerdict{}, nil
}

// The request carries a timeout of its own, so a provider that stops
// answering costs the pass its check and no more. The key travels in the form
// its shape names. The answer is the status and the start of the body,
// because a 401's body is where a provider says why it refused.
func (o *operator) askProvider(ctx context.Context, provider *MetadataProvider, key string) (int, []byte, error) {
	asking, done := context.WithTimeout(ctx, providerCheckTimeout)
	defer done()

	reach := blockOf(provider.block()).reach
	request, err := http.NewRequestWithContext(asking, http.MethodGet,
		o.providerBase(provider)+reach.path, nil)
	if err != nil {
		return 0, nil, err
	}
	request.Header.Set("Accept", jsonContentType)
	if reach.authorize != nil {
		reach.authorize(request, key)
	}

	response, err := o.providerClient.Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer drain(response.Body)
	body, _ := io.ReadAll(io.LimitReader(response.Body, providerBodyLimit))
	return response.StatusCode, body, nil
}

// How much of a check answer's body the Ready message carries. A refusal
// is a short sentence or a small JSON object, and a condition message is
// not the place for a whole page. The check reads more than it keeps, so
// a key that crosses the cut is taken out whole before the cut.
const (
	providerWordsLimit = 512
	providerBodyLimit  = 4 << 10
)

// A message with the provider's own words after it, so a person reads why
// the provider refused from kubectl get alone. A provider that echoes the
// request can echo the key, as sent, as it travels in a query, or as a JSON
// string holds it with or without its slashes escaped, and the status is readable by more people than the
// Secret, so the key never reaches the message. An HTML page is a proxy's
// or a web server's answer, not the provider's words, and it would fill the
// message with markup, so the message leaves it out.
func withProviderWords(message string, body []byte, key string) string {
	words := string(body)
	if key != "" {
		quoted, _ := json.Marshal(key)
		escaped := strings.Trim(string(quoted), `"`)
		words = strings.NewReplacer(key, "<key>", url.QueryEscape(key), "<key>", escaped, "<key>",
			strings.ReplaceAll(escaped, "/", `\/`), "<key>").Replace(words)
	}
	words = strings.TrimSpace(words)
	if strings.HasPrefix(words, "<") {
		return message
	}
	if len(words) > providerWordsLimit {
		words = words[:providerWordsLimit]
	}
	if words == "" {
		return message
	}
	return message + ": " + words
}

// The address the check calls for one provider: the endpoint the block
// names where it names one, and the fixed address of the service where it
// does not. A test replaces the fixed addresses; an endpoint in the spec
// stands as written.
func (o *operator) providerBase(provider *MetadataProvider) string {
	if endpoint := provider.endpoint(); endpoint != "" {
		return endpoint
	}
	return o.providerBases[provider.block()]
}

// The Sources condition's reasons: every named provider resolves, one does
// not exist, the provider that serves a fact is not Ready, or no named
// provider serves a fact this library needs.
const (
	conditionSources = "Sources"

	reasonSourcesReady     = "SourcesReady"
	reasonProviderNotFound = "ProviderNotFound"
	reasonProviderNotReady = "ProviderNotReady"
	reasonFactNotServed    = "FactNotServed"
)

// What the Library's sources resolved to, in the shape a binding takes. An
// empty reason is a Library that names no source, and that Library carries no
// Sources condition at all.
type sourcesVerdict struct {
	reason  string
	message string
}

// The verdict on one Library's ordered sources. The facts a Library needs
// from a provider are identity alone in this plan, so a list where none
// serves identity is a list that fills no gap.
func checkSources(library *Library, providers providerSet) sourcesVerdict {
	namespace := library.Metadata.Namespace
	if len(library.Spec.Sources) == 0 {
		return sourcesVerdict{}
	}
	for _, name := range library.Spec.Sources {
		if _, held := providers[libraryKey(namespace, name)]; !held {
			return sourcesVerdict{
				reason: reasonProviderNotFound,
				message: fmt.Sprintf("the MetadataProvider %s does not exist in namespace %s",
					name, namespace),
			}
		}
	}
	if providers.serving(namespace, library.Spec.Sources, factIdentity) == nil {
		return unservedVerdict(namespace, library.Spec.Sources, providers, factIdentity)
	}
	verdict := sourcesVerdict{
		reason:  reasonSourcesReady,
		message: "the sources serve the facts this library needs",
	}
	// The library works without keywords, so this is not a failure.
	if !namesFact(library, providers, factKeywords) {
		verdict.message += "; no source serves the keywords fact, so no keywords are written and titles are " +
			"missing from the themes: add a MetadataProvider with a tmdb or wikidata block to spec.sources"
	}
	return verdict
}

// Whether one of the library's sources can serve the fact, Ready or not. The
// Ready condition of the provider reports one that is not.
func namesFact(library *Library, providers providerSet, fact string) bool {
	return slices.ContainsFunc(library.Spec.Sources, func(name string) bool {
		provider, held := providers[libraryKey(library.Metadata.Namespace, name)]
		return held && provider.serves(fact)
	})
}

// A list that fills no gap has two reasons, because they call for two
// repairs. A provider that lists the fact and failed its check is a key or
// a Secret to repair, and a list where no provider lists the fact at all
// is a source to add. The message names the provider and the reason its own
// check wrote.
func unservedVerdict(namespace string, sources []string, providers providerSet, fact string) sourcesVerdict {
	for _, name := range sources {
		provider, held := providers[libraryKey(namespace, name)]
		if !held || !provider.serves(fact) {
			continue
		}
		return sourcesVerdict{
			reason: reasonProviderNotReady,
			message: fmt.Sprintf("the MetadataProvider %s is not Ready, with the reason %s",
				name, provider.readyReason()),
		}
	}
	return sourcesVerdict{
		reason:  reasonFactNotServed,
		message: "no source serves the " + fact + " fact",
	}
}

// The reason an entry of status.sources reports when the namespace holds no
// MetadataProvider of that name at all. A missing object has no Ready
// condition, so this reason is the operator's own. Every other reason in the
// list is the provider's.
const reasonMissing = "Missing"

// What one name in spec.sources resolved to on this pass: the block of the
// MetadataProvider that answers for it, whether the provider passed its last
// check, and the reason its Ready condition reports. The list is written to
// status.sources so a person reads which providers the Jobs receive without
// opening a pod's environment.
type librarySource struct {
	Name   string `json:"name"`
	Block  string `json:"block,omitempty"`
	Ready  bool   `json:"ready"`
	Reason string `json:"reason,omitempty"`
}

// One entry per name in spec.sources, in spec order, from the same providerSet
// the pass resolves the blocks and the endpoints from, so the status reports
// the sources the Jobs of this pass receive. A name that spec.sources repeats
// gets one entry per repeat, which is why the list is atomic and not keyed by
// name.
func resolveSources(library *Library, providers providerSet) []librarySource {
	var resolved []librarySource
	for _, name := range library.Spec.Sources {
		entry := librarySource{Name: name, Reason: reasonMissing}
		if provider, held := providers[libraryKey(library.Metadata.Namespace, name)]; held {
			entry.Block = provider.block()
			entry.Ready = provider.ready()
			entry.Reason = provider.readyReason()
		}
		resolved = append(resolved, entry)
	}
	return resolved
}

// The ready sources counted against the sources named, in the form 6/6. The
// SOURCES column of kubectl get prints only this string, so a library that
// asks four of the six sources it names shows 4/6 there.
func sourcesSummary(resolved []librarySource) string {
	if len(resolved) == 0 {
		return ""
	}
	ready := 0
	for _, source := range resolved {
		if source.Ready {
			ready++
		}
	}
	return fmt.Sprintf("%d/%d", ready, len(resolved))
}
