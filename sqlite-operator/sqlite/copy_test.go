package sqlite

import (
	"strings"
	"testing"

	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

func TestCopyName(t *testing.T) {
	long := strings.Repeat("a", 250)
	for _, tc := range []struct{ database, node, want string }{
		{"library", "node-1", "library-node-1"},
		{"library", "node-1.example.com", "library-node-1.example.com"},
		{long, "b", long + "-b"},
		{long, "bbb", LongCopyName(long, "bbb")},
	} {
		t.Run(tc.database+tc.node, func(t *testing.T) {
			got := CopyName(tc.database, tc.node)
			if got != tc.want {
				t.Errorf("the name is %s, want %s", got, tc.want)
			}
			if problems := validation.IsDNS1123Subdomain(got); len(problems) > 0 {
				t.Errorf("%s is not a name: %v", got, problems)
			}
		})
	}
}

func TestLongCopyNameTellsTwoPairsApart(t *testing.T) {
	names := map[string]bool{}
	for _, pair := range [][2]string{
		{"a-b", "c"}, {"a", "b-c"},
		{strings.Repeat("a", 253), "b"}, {strings.Repeat("a", 253), "c"},
		{strings.Repeat("a", 227), ".b"}, // the cut would end in a period
	} {
		name := LongCopyName(pair[0], pair[1])
		if problems := validation.IsDNS1123Subdomain(name); len(problems) > 0 {
			t.Errorf("%s is not a name: %v", name, problems)
		}
		names[name] = true
	}
	if len(names) != 5 {
		t.Errorf("five copies have the names %v", names)
	}
}

func TestACopyThatCanBeAway(t *testing.T) {
	for _, tc := range []struct {
		name string
		list []Condition
		want bool
	}{
		{"no report", nil, false},
		{"only about its disk", []Condition{{Type: SafeToRemove, Status: conditions.True}}, false},
		{"it can", []Condition{{Type: SafeToRemove, Status: conditions.False, Reason: Mounted}, {Type: SafeToEvict, Status: conditions.True}}, true},
		{"it cannot", []Condition{{Type: SafeToEvict, Status: conditions.False}}, false},
		{"nobody knows", []Condition{{Type: SafeToEvict, Status: conditions.Unknown}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := DatabaseCopy{Status: DatabaseCopyStatus{Conditions: tc.list}}
			if got := c.CanBeAway(); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// TestTheCopyThatAnObjectIsAbout has names that say something else.
func TestTheCopyThatAnObjectIsAbout(t *testing.T) {
	owner := func(uid string, controller bool) []meta.OwnerReference {
		return []meta.OwnerReference{{Kind: "Database", Name: "progress", UID: types.UID(uid), Controller: &controller}}
	}
	for _, tc := range []struct {
		name   string
		owners []meta.OwnerReference
		node   string
		want   bool
	}{
		{"it is", owner("uid-1", true), "a", true},
		{"of an earlier Database with the same name", owner("uid-0", true), "a", false},
		{"of another node", owner("uid-1", true), "b", false},
		{"another owner that does not control it", owner("uid-1", false), "a", false},
		{"nobody owns it", nil, "a", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := DatabaseCopy{ObjectMeta: meta.ObjectMeta{Name: "progress-a", OwnerReferences: tc.owners}, Spec: DatabaseCopySpec{Node: tc.node}}
			if got := c.IsFor("uid-1", "a"); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestACopyThatIsRepaired(t *testing.T) {
	for _, tc := range []struct {
		name string
		list []Condition
		want bool
	}{
		{"no report", nil, false},
		{"it is", []Condition{{Type: SafeToEvict, Status: conditions.False, Reason: Repairing}}, true},
		{"between two tries", []Condition{{Type: Ready, Status: conditions.False, Reason: "NotOpen"}, {Type: SafeToEvict, Status: conditions.False, Reason: Repairing}}, true},
		{"it can be away", []Condition{{Type: SafeToEvict, Status: conditions.True, Reason: "HeldElsewhere"}}, false},
		{"it cannot, for another reason", []Condition{{Type: SafeToEvict, Status: conditions.False, Reason: "NotHeldElsewhere"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := DatabaseCopy{Status: DatabaseCopyStatus{Conditions: tc.list}}
			if got := c.IsRepairing(); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}
