package main

import (
	"net/http"
	"reflect"
	"testing"
)

func limitedSink(maximum int, level *int) *Sink {
	return &Sink{
		Metadata: EndpointMeta{Name: testAnalogName},
		Spec:     SinkSpec{Volume: &SinkVolume{Max: &maximum, Level: level}},
	}
}

func runLevels(t *testing.T, control *endpointControl, graph pwGraph) {
	t.Helper()
	if err := control.pass(t.Context(), labEndpoints(), testSpeakers(), graph, nil); err != nil {
		t.Fatal(err)
	}
}

func checkLevels(t *testing.T, record *writeRecord, want ...levelWrite) {
	t.Helper()
	if !reflect.DeepEqual(record.levels, want) {
		t.Errorf("the endpoint received %v, want %v", record.levels, want)
	}
}

func TestNewSinkStartsWithinItsMaximum(t *testing.T) {
	for _, c := range []struct {
		name  string
		graph pwGraph
		level *int
		mute  *bool
		want  int
	}{
		{"default", labGraph(), nil, nil, 45},
		{"unknown gain", suspendedGraph(), nil, nil, 45},
		{"muted", labGraph(), nil, pointerTo(true), 45},
		{"louder declaration", runningAt(.7), pointerTo(70), nil, 45},
		{"quieter declaration", labGraph(), pointerTo(10), nil, 10},
	} {
		t.Run(c.name, func(t *testing.T) {
			api := newEndpointAPI()
			sink := limitedSink(45, c.level)
			sink.Spec.Mute = c.mute
			api.sinks[testAnalogName] = sink
			record := &writeRecord{}
			runLevels(t, testEndpointControl(t, api, record), c.graph)
			checkLevels(t, record, levelWrite{Volume: &c.want, Mute: c.mute})
		})
	}
}

func TestMaximumChangedWhileAudioWasDown(t *testing.T) {
	for _, c := range []struct {
		name          string
		before, after int
		current       float64
		want          []levelWrite
	}{
		{"lowered below current", 75, 40, .65, []levelWrite{{Volume: pointerTo(40)}}},
		{"lowered above current", 75, 40, .25, nil},
		{"raised", 40, 75, .25, nil},
		{"unchanged after a physical adjustment", 40, 40, .9, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			api := newEndpointAPI()
			api.sinks[testAnalogName] = limitedSink(c.before, pointerTo(90))
			ranBefore(t, api, labGraph())
			api.sinks[testAnalogName].Spec.Volume.Max = &c.after
			record := &writeRecord{}
			control := testEndpointControl(t, api, record)
			runLevels(t, control, runningAt(c.current))
			runLevels(t, control, runningAt(.95))
			checkLevels(t, record, c.want...)
		})
	}
}

func TestMuteLeavesThePhysicalLevelAlone(t *testing.T) {
	api := newEndpointAPI()
	api.sinks[testAnalogName] = limitedSink(60, pointerTo(80))
	record := &writeRecord{}
	control := startedControl(t, api, record, runningAt(.35))
	api.sinks[testAnalogName].Spec.Mute = pointerTo(true)
	runLevels(t, control, runningAt(.35))
	checkLevels(t, record, levelWrite{Mute: pointerTo(true)})
}

func sendVolume(t *testing.T, api *endpointAPI, patch string) {
	t.Helper()
	client := testClient(t, api.handler(t))
	if err := client.Request(http.MethodPatch, sinkPath(testAnalogName)+"/status", mergePatchType, []byte(patch), nil); err != nil {
		t.Fatal(err)
	}
}

func TestClientCommandsRespectTheMaximum(t *testing.T) {
	api := newEndpointAPI()
	record := &writeRecord{}
	control := startedControl(t, api, record, suspendedGraph())
	api.sinks[testAnalogName].Spec = limitedSink(45, nil).Spec
	sendVolume(t, api, `{"status":{"commands":{"volume":{"level":95,"mute":true,"at":"2026-12-20T11:00:00Z"}}}}`)
	control.applyAsks(t.Context())
	observed := api.sinks[testAnalogName].Status.Observed
	if observed == nil || observed.Volume == nil || *observed.Volume != 45 || observed.Mute == nil || !*observed.Mute {
		t.Errorf("the command reported %+v, want 45 percent and muted", observed)
	}
	sendVolume(t, api, `{"status":{"commands":{"volume":{"level":20,"mute":false,"at":"2026-12-20T11:00:01Z"}}}}`)
	control.applyAsks(t.Context())
	api.sinks[testAnalogName].Spec.Volume.Max = pointerTo(35)
	runLevels(t, control, staleGraph(1))
	checkLevels(t, record, levelWrite{Volume: pointerTo(45), Mute: pointerTo(true)}, levelWrite{Volume: pointerTo(20), Mute: pointerTo(false)})
}

func TestReturningSpeakerSkipsTheCommandFromAnotherMachine(t *testing.T) {
	api := newEndpointAPI()
	record := &writeRecord{}
	control := startedControl(t, api, record, labGraph())
	api.sinks[testSpeakerName].Status.Node = "liken-2"
	writeVolumeAsk(api, testSpeakerName, 80, firstAsk)
	runLevels(t, control, labGraph())
	control.applyAsks(t.Context())
	writeVolumeAsk(api, testSpeakerName, 25, secondAsk)
	control.applyAsks(t.Context())
	checkLevels(t, record, levelWrite{Volume: pointerTo(25), Mute: pointerTo(false)})
}

func TestLoweringMaximumOnAnIdleSinkUsesItsLastWrite(t *testing.T) {
	api := newEndpointAPI()
	record := &writeRecord{}
	control := startedControl(t, api, record, staleGraph(.2))
	writeVolumeAsk(api, testAnalogName, 80, firstAsk)
	control.applyAsks(t.Context())
	api.sinks[testAnalogName].Spec = limitedSink(55, nil).Spec
	runLevels(t, control, staleGraph(.2))
	runLevels(t, control, staleGraph(.2))
	checkLevels(t, record, levelWrite{Volume: pointerTo(80), Mute: pointerTo(false)}, levelWrite{Volume: pointerTo(55)})
}

func TestLoweringTheMaximumAcrossARestart(t *testing.T) {
	for _, c := range []struct {
		name     string
		command  int
		graph    pwGraph
		want     []levelWrite
		observed int
	}{
		{"idle and quieter than the stale graph", 20, staleGraph(1), nil, 20},
		{"idle and louder than the stale graph", 80, staleGraph(.2), []levelWrite{{Volume: pointerTo(55)}}, 55},
		{"idle and no graph reading", 80, suspendedGraph(), []levelWrite{{Volume: pointerTo(55)}}, 55},
		{"hardware now quieter than the command", 80, runningAt(.2), nil, 20},
		{"hardware now louder than the command", 20, runningAt(.8), []levelWrite{{Volume: pointerTo(55)}}, 80},
	} {
		t.Run(c.name, func(t *testing.T) {
			api := newEndpointAPI()
			before := startedControl(t, api, &writeRecord{}, staleGraph(.5))
			writeVolumeAsk(api, testAnalogName, c.command, firstAsk)
			before.applyAsks(t.Context())
			api.sinks[testAnalogName].Spec = limitedSink(55, nil).Spec
			record := &writeRecord{}
			after := testEndpointControl(t, api, record)
			runLevels(t, after, c.graph)
			runLevels(t, after, c.graph)
			checkLevels(t, record, c.want...)
			checkObservedVolume(t, api, c.observed)
		})
	}
}

func checkObservedVolume(t *testing.T, api *endpointAPI, want int) {
	t.Helper()
	got := api.sinks[testAnalogName].Status.Observed
	if got == nil || got.Volume == nil {
		t.Fatalf("missing volume in status.observed, want %d percent", want)
	}
	if *got.Volume != want {
		t.Errorf("observed volume = %d percent, want %d percent", *got.Volume, want)
	}
}

func TestRebuiltSpeakerKeepsItsPhysicalVolumeWithinTheMaximum(t *testing.T) {
	for _, c := range []struct {
		name string
		max  *int
		want []levelWrite
	}{
		{"default", nil, nil},
		{"quiet speaker", pointerTo(75), nil},
		{"loud speaker", pointerTo(15), []levelWrite{{Volume: pointerTo(15)}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			api := newEndpointAPI()
			record := &writeRecord{}
			graph := turnedDownGraph()
			control := startedControl(t, api, record, graph)
			api.sinks[testSpeakerName].Spec.Volume = &SinkVolume{Max: c.max}
			speaker := graph.Speakers[testSpeakerAddress]
			speaker.NodeID++
			graph.Speakers[testSpeakerAddress] = speaker
			runLevels(t, control, graph)
			checkLevels(t, record, c.want...)
		})
	}
}
