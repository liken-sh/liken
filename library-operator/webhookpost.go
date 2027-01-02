package main

// webhookpost.go gives the Job of a walk the addresses that a Library names in
// spec.webhooks (plan 99). The close container posts the walk to them after its
// hand-off, so every row the document names is safe on another machine before a
// receiver reads it.
// A receiver that refuses or does not answer does not fail the Job, because
// the catalog holds the titles. The delivery is a runs row of its own worker,
// which the close container hands off as it does the phases' run, so
// status.runs shows the last delivery and the address that refused it.

import (
	"encoding/json"
	"strconv"
)

// The worker whose runs row records the last delivery of a Library's
// webhooks.
const workerWebhooks = "webhooks"

// The environment of the walk's containers. The scan reads whether to note the
// videos before it walks. The close container reads the addresses as one JSON
// list, and the token of each address that names a Secret from its own
// variable, which a secretKeyRef fills, so no container reads the API server.
const (
	libraryNoteVideosVariable = "LIBRARY_NOTE_VIDEOS"
	libraryWebhooksVariable   = "LIBRARY_WEBHOOKS"
	webhookTokenPrefix        = "LIBRARY_WEBHOOK_TOKEN_"
)

// The variable that carries the token of the address at one position of
// spec.webhooks.
func webhookTokenVariable(position int) string {
	return webhookTokenPrefix + strconv.Itoa(position)
}

// The environment the walk's containers take for a Library that names
// webhooks. The scan notes the videos before it walks, after its copy holds
// the write the phases wait for, which every walk's scan takes
// (walkContainer). The close container takes the addresses, and each token
// through a secretKeyRef. A Job that does not walk changes no video, so it
// takes none of them.
func withWebhookEnv(library *Library, plan libraryJob, containers []Container) {
	if len(library.Spec.Webhooks) == 0 || plan.mode != jobModeWalk {
		return
	}
	for at := range containers {
		switch containers[at].Name {
		case scanPhase:
			containers[at].Env = append(containers[at].Env,
				EnvVar{Name: libraryNoteVideosVariable, Value: "true"})
		case closeMode:
			containers[at].Env = append(containers[at].Env, webhookEnv(library.Spec.Webhooks)...)
		}
	}
}

// The close container's variables: the addresses as one JSON list, and one
// variable for each address that names a Secret.
func webhookEnv(webhooks []LibraryWebhook) []EnvVar {
	urls := make([]string, 0, len(webhooks))
	for _, webhook := range webhooks {
		urls = append(urls, webhook.URL)
	}
	list, _ := json.Marshal(urls)
	env := []EnvVar{{Name: libraryWebhooksVariable, Value: string(list)}}
	for position, webhook := range webhooks {
		if webhook.SecretRef == nil {
			continue
		}
		env = append(env, EnvVar{Name: webhookTokenVariable(position), ValueFrom: &EnvVarSource{
			SecretKeyRef: &SecretKeySelector{Name: webhook.SecretRef.Name, Key: webhook.SecretRef.secretKey()},
		}})
	}
	return env
}
