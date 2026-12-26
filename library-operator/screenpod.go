package main

// The screen pod is what a delegated Player becomes: one pod per
// Player, in the Player's namespace and owned by it, so deleting the Player
// tears it down. It holds the media browser.
//
// The browser reads the catalog and the watch history from the two Databases of
// the namespace, which the CSI driver of sqlite-operator mounts, and it draws
// poster art from every Library's
// storage claim in the namespace, each mounted read-only. The art it scaled is
// on a claim of the screen's own (screenclaim.go). It draws on the
// screen media-operator claimed for the Player: the pod holds that claim, and
// the browser container takes the requests media-operator named in it.

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The container's name reaches a person through kubectl logs, so it
const browserContainer = "browser"

// The port the browser serves Prometheus metrics on, and the name a
// PodMonitor reads it by. Milestone 65 puts every process on 9200,
// since a pod on the cluster network has its own port space; only a
// host-network pod needs a port of its own.
const (
	browserMetricsPort     = 9200
	browserMetricsPortName = "metrics"
)

// The name label value a screen pod carries. It is neither a
// worker Job's value nor the reporter's, so one list answers one
// kind of pod.
const screenLabelValue = "library-media-browser"

// The label that names the Player a screen pod draws for, beside the
// name label above. A person lists one Player's pod by this pair.
const playerLabelKey = "library.liken.sh/player"

// Where the operator mounts the Libraries of the namespace, one
// directory per Library under this root. The browser reads a title's poster
// from the mount its library root names.
const librariesMountPath = "/libraries"

// The pod-local name of the display claim. The pod holds
// media-operator's ResourceClaim under this name, and the browser container's
// resource claims refer to the same name.
const displayClaimName = "devices"

// How long the kubelet waits between the SIGTERM and the kill on a
// screen pod. The browser writes to neither Database, so a kill costs no
// data. The container's first process passes the
// SIGTERM to the browser it runs as a child, and the browser has no
// handler, so it ends at once. The grace bounds a stop that does not.
const screenGracePeriod = 15

// The seconds the browser waits for a window before it exits 7 and the
// container's first process starts it again. It is also how long the browser
// shows an old picture, because it can't draw, before it exits 8 and the
// kubelet starts the container again. The container reads the variable; a run
// outside a pod sets none and waits forever.
const (
	windowGraceVariable = "WINDOW_GRACE_SECONDS"
	// The zone the browser's clock and its day's draw read, the standard
	// name and not a LIBRARY_ one, because glibc reads it.
	timeZoneVariable   = "TZ"
	windowGraceSeconds = "15"
)

// The variables that carry status.idle into the browser. They are the
// names media-operator's own client reads, and the media-screen crate
// both clients link reads them in its wiring.rs, so the two clients of
// one contract are wired the same way. They name the broker, the
// Player's own object name that every focus mark holds, the retained
// status, the level, the commands topic that carries the play-next ask,
// the power topic a power press publishes on in the room mode, the panel
// topic the client states the panel desire on, and the two
// newline-joined lists of the unit's controllers. The level variable is
// absent for a unit with no sinks.
const (
	mediaBusAddressVariable    = "MEDIA_BUS_ADDRESS"
	mediaPlayerNameVariable    = "MEDIA_PLAYER_NAME"
	mediaStatusTopicVariable   = "MEDIA_PLAYER_STATUS_TOPIC"
	mediaVolumeTopicVariable   = "MEDIA_PLAYER_VOLUME_TOPIC"
	mediaCommandsTopicVariable = "MEDIA_PLAYER_COMMANDS_TOPIC"
	// The power topic. The browser publishes a remote power press on
	// it while the Player's retained status states the power mode
	// room, which media-operator states while the unit's screen is
	// wired through a Receiver. In the mode screen the press stays a
	// shade.
	mediaPowerTopicVariable         = "MEDIA_PLAYER_POWER_TOPIC"
	mediaPanelTopicVariable         = "MEDIA_PLAYER_PANEL_TOPIC"
	mediaRemoteEventsTopicsVariable = "MEDIA_REMOTE_EVENTS_TOPICS"
	mediaRemoteFocusTopicsVariable  = "MEDIA_REMOTE_FOCUS_TOPICS"
)

// The media-screen crate puts the pod's namespace in the browser's MQTT
// client identifier, because one broker serves every namespace
// (busClientID). The kubelet sets it from the downward API, and the crate
// stops the browser when it has a broker and no namespace.
const podNamespaceVariable = "POD_NAMESPACE"

// The two windows the browser runs itself, in seconds. They are always
// set beside the bus block, because the crate holds the timers and an
// absent variable is not a policy a client can read. Zero on the fade
// means the screen never fades on its own, and zero on the off window
// leaves the panel lit.
const (
	idleFadeAfterSecondsVariable = "IDLE_FADE_AFTER_SECONDS"
	idleOffAfterSecondsVariable  = "IDLE_OFF_AFTER_SECONDS"
)

// The topic the browser publishes a play request on. It is this
// operator's own variable and not media-operator's, because this
// operator names the topic and reads it.
const libraryPlayTopicVariable = "LIBRARY_PLAY_TOPIC"

// The topic the browser keeps who is watching on. The browser writes
// it retained and reads it back at startup, so a screen pod that
// restarts inside the idle window draws the room it had. It is this
// operator's own variable for the same reason the play topic is.
const libraryAudienceTopicVariable = "LIBRARY_AUDIENCE_TOPIC"

// The branch of the tree that holds the namespace's plays. The browser
// publishes each mark a person sets under it, at
// {branch}/mark-{player}-{at}/mark, where the progress role records it.
// The browser reads the Player's name from media-operator's own variable.
const libraryPlaysTopicVariable = "LIBRARY_PLAYS_TOPIC"

// The branch of the tree that holds the namespace's recommendations. The
// browser publishes each one a person sends under it, and the progress role
// records it there.
const libraryRecommendationsTopicVariable = "LIBRARY_RECOMMENDATIONS_TOPIC"

// The topics of the totals of the two stores (copytotals.go). The browser
// compares its own copies with them, draws how much of the catalog has
// arrived, and exports both comparisons as metrics.
const (
	libraryCatalogTotalsTopicVariable  = "LIBRARY_CATALOG_TOTALS_TOPIC"
	libraryProgressTotalsTopicVariable = "LIBRARY_PROGRESS_TOTALS_TOPIC"
)

// ScreenPodName is the pod one Player becomes. The name is derived
// rather than generated, so every pass names the same pod and the operator
// needs no record of what it created.
func screenPodName(player string) string {
	return player + "-media-browser"
}

// screenLabels is what one Player's screen pod carries: the name
// label a list of this operator's screens selects on, and the Player it
// draws for.
func screenLabels(player string) map[string]string {
	return map[string]string{
		scannerLabelKey: screenLabelValue,
		playerLabelKey:  player,
	}
}

// PlayerOwner ties the pod's life to the Player's. Controller is true
// because exactly one thing manages this pod, and the UID is what the garbage
// collector matches: a Player deleted and recreated under the same name is a
// different owner, and the old pod goes.
func playerOwner(player *Player) OwnerReference {
	return OwnerReference{
		APIVersion: playerAPIVersion,
		Kind:       "Player",
		Name:       player.Metadata.Name,
		UID:        player.Metadata.UID,
		Controller: true,
	}
}

// BuildScreenPod writes the pod one delegated Player becomes. It is a
// function of the Player, the namespace's Libraries, and the operator's own
// settings alone, so two passes over an unchanged namespace build the same
// pod, which is what makes the template hash mean anything. The Libraries are
// read in name order for the same reason. artSize is the size of the art claim.
func buildScreenPod(player *Player, libraries []Library, catalog *NamespaceCatalog, artSize, browserImage string, bus busEndpoint, household *MediaPreferencesSpec) *Pod {
	grace := int64(screenGracePeriod)
	// The browser holds no Kubernetes credential, and nothing in the pod
	// speaks to the API server.
	noToken := false
	shown := slices.Clone(libraries)
	slices.SortFunc(shown, func(one, other Library) int {
		return strings.Compare(one.Metadata.Name, other.Metadata.Name)
	})

	volumes := []Volume{}
	// Each Library brings the claim that holds the files this screen
	// reads: the art claim of a franchises library, and the storage claim
	// of every other kind.
	for index := range shown {
		library := &shown[index]
		volumes = append(volumes, Volume{
			Name: libraryVolumeName + "-" + library.Metadata.Name,
			PersistentVolumeClaim: &PersistentVolumeClaimVolumeSource{
				ClaimName: library.Spec.screenClaim(),
				ReadOnly:  true,
			},
		})
	}
	volumes = append(volumes, screenArtVolume(player, catalog), peopleVolume())
	// A namespace with no single Catalog has no Databases, and its screens draw
	// no library.
	if catalog != nil {
		volumes = append(volumes,
			databaseVolume(databaseVolumeName, catalogDatabaseName(catalog.Metadata.Name)),
			databaseVolume(progressDatabaseVolumeName, progressDatabaseName(catalog.Metadata.Name)))
	}

	return &Pod{
		APIVersion: podAPIVersion,
		Kind:       "Pod",
		Metadata: ObjectMeta{
			Name:            screenPodName(player.Metadata.Name),
			Namespace:       player.Metadata.Namespace,
			Labels:          screenLabels(player.Metadata.Name),
			OwnerReferences: []OwnerReference{playerOwner(player)},
		},
		Spec: PodSpec{
			// A screen is a standing service, so the kubelet restarts a
			// container that exits rather than letting the pod end. The
			// container exits only on a crash: the browser that the window
			// watchdog exits starts again inside it.
			RestartPolicy:                 "Always",
			TerminationGracePeriodSeconds: &grace,
			AutomountServiceAccountToken:  &noToken,
			Containers: []Container{
				browserSidecar(player, shown, catalog, artSize, browserImage, bus, household),
			},
			Volumes: volumes,
			// The display claim media-operator stood for this Player.
			// The pod holds it, and the browser container takes the requests
			// inside it.
			ResourceClaims: []PodResourceClaim{
				{Name: displayClaimName, ResourceClaimName: player.idle().Claim},
			},
			Tolerations: screenTolerations(),
		},
	}
}

// The one taint a screen pod accepts. A cluster owner taints a machine
// that exists to drive one screen, which keeps scan jobs and
// every other pod off a small box. The screen pod belongs
// there: its display claim already pins it to that machine.
//
// The toleration names the key and NoSchedule alone. It tolerates no
// NoExecute taint, so the node controller still evicts the browser from
// a node that goes unreachable or runs out of disk.
func screenTolerations() []Toleration {
	return []Toleration{
		{Key: playerTaintKey, Operator: "Exists", Effect: "NoSchedule"},
	}
}

// BrowserSidecar builds the container that draws the wall. It learns
// the two Databases and every library root from its arguments
// alone, because it holds no API credential to look one up with. Each library
// claim is mounted read-only, so the browser cannot write to a media volume
// whatever it does.
func browserSidecar(player *Player, libraries []Library, catalog *NamespaceCatalog, artSize, image string, bus busEndpoint, household *MediaPreferencesSpec) Container {
	topicBase := bus.base
	args := []string{
		// The rows of each Database, and the socket on which the agent of the
		// CSI driver says which rows changed.
		"--catalog", path.Join(databaseMountPath, storeFileName),
		"--catalog-socket", path.Join(databaseMountPath, storeAgentName),
		"--progress", path.Join(progressDatabaseMountPath, storeFileName),
		"--progress-socket", path.Join(progressDatabaseMountPath, storeAgentName),
		// The people file the pass writes for the namespace.
		"--people", peopleFilePath(),
		"--cache-dir", artCachePath,
		"--dialogue-index", dialogueIndexPath,
	}
	mounts := []VolumeMount{
		{Name: artCacheVolumeName, MountPath: artCacheMountPath},
		{Name: peopleVolumeName, MountPath: peopleMountPath, ReadOnly: true},
	}
	if catalog != nil {
		args = append(args, artCacheArgs(artSize)...)
		mounts = append(mounts,
			VolumeMount{Name: databaseVolumeName, MountPath: databaseMountPath, ReadOnly: true},
			VolumeMount{Name: progressDatabaseVolumeName, MountPath: progressDatabaseMountPath, ReadOnly: true})
	}
	for index := range libraries {
		library := &libraries[index]
		mountPath := path.Join(librariesMountPath, library.Metadata.Name)
		mounts = append(mounts, VolumeMount{
			Name:      libraryVolumeName + "-" + library.Metadata.Name,
			MountPath: mountPath,
			ReadOnly:  true,
		})
		// The browser keys a title's library by namespace and name, the
		// same key the catalog rows carry, and reads that library's files
		// under the library's root inside the claim it mounts.
		args = append(args, "--library-root", fmt.Sprintf("%s/%s=%s",
			library.Metadata.Namespace, library.Metadata.Name,
			path.Join(mountPath, library.Spec.screenRoot())))
	}

	claims := []ResourceClaim{}
	for _, request := range player.idle().Requests {
		claims = append(claims, ResourceClaim{Name: displayClaimName, Request: request})
	}

	idle := player.idle()
	environment := []EnvVar{
		{Name: windowGraceVariable, Value: windowGraceSeconds},
		// The browser's own metrics listener, on milestone 65's port for
		// it. This is not gated behind a Player's bus wiring below: a
		// browser drawing no room's remotes still has a frame time and
		// an art cache worth a graph.
		{Name: metricsAddressVariable, Value: ":" + strconv.Itoa(browserMetricsPort)},
	}
	// The clock reads TZ against the image's tz database. Set it only
	// when the household stated a zone, so an unset zone leaves the pod
	// on UTC, the way media-operator's own pods do. The template hash
	// rolls the pod when the zone changes.
	if household != nil && household.TimeZone != "" {
		environment = append(environment, EnvVar{Name: timeZoneVariable, Value: household.TimeZone})
	}
	if preferences := screenPreferences(player, household); preferences != "" {
		environment = append(environment, EnvVar{Name: mediaPreferencesVariable, Value: preferences})
	}
	if seasons := screenSeasons(catalog); seasons != "" {
		environment = append(environment, EnvVar{Name: seasonsVariable, Value: seasons})
	}
	// A Player whose status names a bus gets the wiring, and its browser
	// takes the room's remotes. A Player under an older media-operator
	// gets none of it, and its browser opens no connection and takes the
	// keyboard alone. The template hash rolls the pod when the block
	// appears.
	//
	// The browser connects to the broker that LIBRARY_BROKER names, and
	// not to the address in the Player's status, because the operator
	// gives the pod the certificate and the CA of that Broker. Both
	// operators name the same Broker.
	if wiring := idle.Bus; wiring != nil {
		environment = append(environment,
			EnvVar{Name: mediaBusAddressVariable, Value: bus.address},
			EnvVar{Name: podNamespaceVariable, ValueFrom: &EnvVarSource{
				FieldRef: &ObjectFieldSelector{FieldPath: podNamespaceFieldPath},
			}},
			// The Player's own object name, which is what every focus
			// mark holds. A client that reads no name matches no mark
			// and answers no press.
			EnvVar{Name: mediaPlayerNameVariable, Value: player.Metadata.Name},
			EnvVar{Name: mediaStatusTopicVariable, Value: wiring.StatusTopic},
		)
		// The level topic is the speaker gate as well as the address,
		// so a unit with no sinks carries no variable rather than an
		// empty one.
		if wiring.VolumeTopic != "" {
			environment = append(environment,
				EnvVar{Name: mediaVolumeTopicVariable, Value: wiring.VolumeTopic})
		}
		// The power topic is copied as it stands, with no condition on
		// it. media-operator states it for every unit, so wiring or
		// removing a Receiver changes the retained status and not this
		// template, and the pod is not replaced. The retained status
		// says where a power press goes. An older media-operator states
		// the topic only for a unit with a Receiver, and the browser
		// reads the empty value as no topic.
		environment = append(environment,
			EnvVar{Name: mediaPowerTopicVariable, Value: wiring.PowerTopic},
			EnvVar{Name: mediaCommandsTopicVariable, Value: wiring.CommandsTopic},
			EnvVar{Name: mediaPanelTopicVariable, Value: wiring.PanelTopic},
		)
		environment = append(environment, remoteTopics(wiring.Remotes)...)
		environment = append(environment,
			EnvVar{Name: idleFadeAfterSecondsVariable,
				Value: strconv.FormatInt(idle.FadeAfterSeconds, 10)},
			EnvVar{Name: idleOffAfterSecondsVariable,
				Value: strconv.FormatInt(idle.OffAfterSeconds, 10)},
			// The play topic travels with the rest, because it is the
			// same connection. A browser with no broker publishes no
			// request, so the topic alone would name nothing.
			EnvVar{Name: libraryPlayTopicVariable, Value: playRequestTopic(
				topicBase, player.Metadata.Namespace, player.Metadata.Name)},
			// The audience topic travels with it, on the same
			// connection. The browser keeps the room there, so the
			// picker comes up after a restart only where the answer
			// is older than the idle window.
			EnvVar{Name: libraryAudienceTopicVariable, Value: audienceTopic(
				topicBase, player.Metadata.Namespace, player.Metadata.Name)},
			// The marks travel on the same connection, into the tree the
			// progress role reads, and so do the recommendations.
			EnvVar{Name: libraryPlaysTopicVariable, Value: playsBranch(
				topicBase, player.Metadata.Namespace)},
			EnvVar{Name: libraryRecommendationsTopicVariable, Value: recommendationsBranch(
				topicBase, player.Metadata.Namespace)},
			EnvVar{Name: libraryCatalogTotalsTopicVariable, Value: catalogTotalsTopic(
				topicBase, player.Metadata.Namespace)},
			EnvVar{Name: libraryProgressTotalsTopicVariable, Value: progressTotalsTopic(
				topicBase, player.Metadata.Namespace)},
		)
	}

	return Container{
		Name:  browserContainer,
		Image: image,
		Args:  args,
		Env:   environment,
		Ports: []ContainerPort{
			{Name: browserMetricsPortName, ContainerPort: browserMetricsPort},
		},
		VolumeMounts:    mounts,
		Resources:       ResourceRequirements{Claims: claims},
		SecurityContext: unprivileged(),
	}
}

// remoteTopics is the unit's controllers as the two newline-joined
// lists the crate reads. They pair by position: a line's number is the
// controller's place in spec.remotes, which is the index a focus moment
// carries, so a controller with no focus topic contributes an empty
// line rather than shifting the pairing. A unit with no controllers
// carries neither variable.
func remoteTopics(remotes []PlayerIdleRemote) []EnvVar {
	if len(remotes) == 0 {
		return nil
	}
	events := make([]string, 0, len(remotes))
	focuses := make([]string, 0, len(remotes))
	for _, remote := range remotes {
		events = append(events, remote.Events)
		focuses = append(focuses, remote.Focus)
	}
	return []EnvVar{
		{Name: mediaRemoteEventsTopicsVariable, Value: strings.Join(events, "\n")},
		{Name: mediaRemoteFocusTopicsVariable, Value: strings.Join(focuses, "\n")},
	}
}

// ReconcileScreens brings one namespace's screen pods into line. A
// Player that names this operator as its idle controller gets its claim and a
// pod, and a Player that names another, or none, loses the pod that stands
// for it.
//
// The operator sends two other deletes here. media-operator deletes
// the pod itself when the claim under it must be replaced, and the next pass
// creates it again. On a node-local class, a screen the scheduler has
// refused for longer than the grace loses its pod and its claim,
// which is the recovery in screenclaim.go.
//
// A failure on one Player is reported and the pass carries on, because
// one broken screen must not hold up another room's.
func (o *operator) reconcileScreens(ctx context.Context, namespace string, catalog *NamespaceCatalog, players []Player, libraries []Library, people []Person, screens []Pod, now time.Time) {
	// The people file stands before any pod, so a screen created on this
	// pass mounts a map that exists. A namespace whose Players are all
	// undelegated gets the map too, at the cost of one small object.
	var owners []OwnerReference
	if catalog != nil {
		owners = []OwnerReference{catalogObjectOwner(catalog)}
	}
	if err := o.standPeopleConfigMap(ctx, namespace, owners, people); err != nil {
		fmt.Fprintf(os.Stderr, "standing the people of %s: %v\n", namespace, err)
	}
	inNamespace := []Library{}
	for index := range libraries {
		if libraries[index].Metadata.Namespace == namespace {
			inNamespace = append(inNamespace, libraries[index])
		}
	}
	// The screen pods that stand in this namespace now, by name. A
	// Player this operator does not serve costs no request unless one
	// of them is its pod, so a cluster full of undelegated units sends
	// no delete on every pass.
	standing := map[string]*Pod{}
	for index := range screens {
		if screens[index].Metadata.Namespace == namespace {
			standing[screens[index].Metadata.Name] = &screens[index]
		}
	}

	for index := range players {
		player := &players[index]
		if player.Metadata.Namespace != namespace {
			continue
		}
		name := player.Metadata.Name
		if !player.delegated() {
			if standing[screenPodName(name)] == nil {
				continue
			}
			if err := DeletePod(ctx, o.client, namespace, screenPodName(name)); err != nil {
				fmt.Fprintf(os.Stderr, "stopping the screen of %s/%s: %v\n", namespace, name, err)
			}
			continue
		}
		// The recovery runs before the claim and the pod, because a
		// pass that has just deleted both creates them on the next one.
		recovered, err := o.recoverUnschedulableScreen(ctx, player, standing[screenPodName(name)], now)
		if err != nil {
			fmt.Fprintf(os.Stderr, "recovering the screen of %s/%s: %v\n", namespace, name, err)
			continue
		}
		if recovered {
			continue
		}
		artSize := ""
		if catalog != nil {
			// A pod that mounts a Database that is not there would wait for it,
			// and a live screen draws what it has.
			if !o.databases[namespace].stand() {
				continue
			}
			if artSize, err = o.standScreenClaim(ctx, player, catalog); err != nil {
				fmt.Fprintf(os.Stderr, "standing the claim of the screen of %s/%s: %v\n",
					namespace, name, err)
				continue
			}
		}
		desired := buildScreenPod(player, inNamespace, catalog, artSize, o.browserImage, o.jobBus(), o.household)
		if _, err := o.standPod(ctx, desired, now); err != nil {
			fmt.Fprintf(os.Stderr, "standing the screen of %s/%s: %v\n", namespace, name, err)
		}
	}
}

// ScreenNamespaces is every namespace that holds a Player, in name
// order. The pass reconciles the screens one namespace at a time, because a
// screen pod mounts the Libraries of its own namespace and no other.
func screenNamespaces(players []Player) []string {
	namespaces := map[string]bool{}
	for index := range players {
		namespaces[players[index].Metadata.Namespace] = true
	}
	return slices.Sorted(maps.Keys(namespaces))
}
