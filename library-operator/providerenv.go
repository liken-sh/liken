package main

// The provider keys the containers of a library Job read. Every container that asks
// a provider reads the same set, so the Job builder calls one function and a
// new container gains the keys with it.
// The rest of the set travels the same way: the source order, the languages,
// and the address of every source that names one. The container's own read of
// the set is the line of answerers it asks.

import (
	"slices"
	"strings"
)

// The variable that carries the source order into every facts container: the
// block of each Ready source the Library names, in spec.sources order,
// separated by commas. A container needs it because the two rules for who
// answers read the Library's own order, and a container holds no API
// credential to read the Library itself.
const librarySourcesVariable = "LIBRARY_SOURCES"

// The variable that names the blocks that may answer the keywords fact, in
// the same order. The nfo container serves other facts from other blocks, and
// a provider's spec.facts can leave the keywords alone out.
const keywordSourcesVariable = "KEYWORD_SOURCES"

// The variable that carries the languages a container prefers, most preferred
// first, separated by commas.
const libraryLanguagesVariable = "LIBRARY_LANGUAGES"

// The language a container reads where the library and the household name
// none.
const defaultLanguage = "en"

// The variable one provider block's key travels in: the block name in
// capitals, then _TOKEN. TMDB_TOKEN, the one the identity fact reads, is that
// rule for tmdb.
func providerTokenVariable(block string) string {
	return strings.ToUpper(block) + "_TOKEN"
}

// The variable one provider block's address travels in: the block name in
// capitals, then _ENDPOINT. A block whose spec names an address names no
// Secret, so the address is the whole account.
func providerEndpointVariable(block string) string {
	return strings.ToUpper(block) + "_ENDPOINT"
}

// Every key the Library's sources reach, in the order spec.sources names
// them. A provider that is not Ready contributes none, because a secretKeyRef
// to a Secret that does not exist holds the pod out of Running. A provider
// that takes no key contributes none. The first account of a block wins,
// because two accounts cannot share one variable name.
func providerKeyEnv(library *Library, providers providerSet) []EnvVar {
	keys := []EnvVar{}
	held := map[string]bool{}
	for _, name := range library.Spec.Sources {
		provider, exists := providers[libraryKey(library.Metadata.Namespace, name)]
		if !exists || !provider.ready() {
			continue
		}
		block := provider.block()
		reference := provider.secretRef()
		if reference == nil || held[block] {
			continue
		}
		held[block] = true
		keys = append(keys, EnvVar{
			Name: providerTokenVariable(block),
			ValueFrom: &EnvVarSource{SecretKeyRef: &SecretKeySelector{
				Name: reference.Name,
				Key:  reference.secretKey(),
			}},
		})
	}
	return keys
}

// The whole provider environment of a facts container: the keys, and the
// order the blocks are asked in. Both come from one walk of spec.sources, so
// the container asks in the order a person wrote.
// The languages travel with the keys, from the same call, and so does the time
// of the newest title.ratings where an imdb provider answers the rating.
func providerEnv(library *Library, providers providerSet, languages []string) []EnvVar {
	env := append(providerKeyEnv(library, providers),
		EnvVar{Name: librarySourcesVariable, Value: strings.Join(sourceBlocks(library, providers), ",")},
		EnvVar{Name: keywordSourcesVariable, Value: strings.Join(blocksServing(library, providers, factKeywords), ",")},
		EnvVar{Name: libraryLanguagesVariable,
			Value: strings.Join(libraryLanguages(library, languages), ",")})
	env = append(env, providerEndpointEnv(library, providers)...)
	return append(env, imdbRatingEnv(library, providers)...)
}

// The library's own languages first, then the household's that the library
// did not name, and English where neither names one.
func libraryLanguages(library *Library, household []string) []string {
	union := []string{}
	held := map[string]bool{}
	for _, tag := range slices.Concat(library.Spec.Languages, household) {
		key := strings.ToLower(tag)
		if key == "" || held[key] {
			continue
		}
		held[key] = true
		union = append(union, tag)
	}
	if len(union) == 0 {
		return []string{defaultLanguage}
	}
	return union
}

// The address of the first Ready source of each block that names one, in
// spec.sources order. The first one wins for the same reason the first key of
// a block wins: one variable holds one value.
// A block that is one service at one fixed address contributes none.
func providerEndpointEnv(library *Library, providers providerSet) []EnvVar {
	addresses := []EnvVar{}
	held := map[string]bool{}
	for _, name := range library.Spec.Sources {
		provider, exists := providers[libraryKey(library.Metadata.Namespace, name)]
		if !exists || !provider.ready() {
			continue
		}
		block := provider.block()
		if !blockOf(block).endpoint || held[block] {
			continue
		}
		held[block] = true
		if endpoint := provider.endpoint(); endpoint != "" {
			addresses = append(addresses, EnvVar{
				Name: providerEndpointVariable(block), Value: endpoint})
		}
	}
	return addresses
}

// Which blocks reach the container: the block of every Ready source the
// Library names, in order, with the first account of a block winning, as the
// keys do. A block that takes no account is named here too, because a
// provider with no key still answers.
func sourceBlocks(library *Library, providers providerSet) []string {
	blocks := []string{}
	held := map[string]bool{}
	for _, name := range library.Spec.Sources {
		provider, exists := providers[libraryKey(library.Metadata.Namespace, name)]
		if !exists || !provider.ready() {
			continue
		}
		block := provider.block()
		if block == "" || held[block] {
			continue
		}
		held[block] = true
		blocks = append(blocks, block)
	}
	return blocks
}

// The blocks of sourceBlocks that have a Ready provider that serves the fact.
// Where a Library names two accounts of one block, the key of the first is
// the one in the container, whichever of them serves the fact.
func blocksServing(library *Library, providers providerSet, fact string) []string {
	return slices.DeleteFunc(sourceBlocks(library, providers), func(block string) bool {
		return !slices.ContainsFunc(library.Spec.Sources, func(name string) bool {
			provider, exists := providers[libraryKey(library.Metadata.Namespace, name)]
			return exists && provider.ready() && provider.block() == block && provider.serves(fact)
		})
	})
}
