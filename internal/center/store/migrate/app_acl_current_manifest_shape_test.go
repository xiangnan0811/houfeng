package migrate

import (
	"errors"
	"fmt"
	"sort"
	"testing"

	"houfeng/db/migrations"
)

func TestClassifyAppACLCurrentManifestShapeRegisteredChains(t *testing.T) {
	current, err := compileAppACLCurrentSourceContract(migrations.FS, appACLCurrentMigrationFragments)
	if err != nil {
		t.Fatal(err)
	}
	transitions, err := compileAppACLCurrentTransitions(current, appACLCurrentTransitionDefinitions)
	if err != nil {
		t.Fatal(err)
	}
	currentPrivileges, err := appACLCurrentTransitionPrivilegeBody(current)
	if err != nil {
		t.Fatal(err)
	}
	currentGenesis, err := NewAppACLManifestPersistedV1(
		1,
		appACLCurrentTransitionMigrator,
		[32]byte{},
		current.sources.canonicalSet,
		currentPrivileges,
	)
	if err != nil {
		t.Fatal(err)
	}
	currentApplied := appACLCurrentShapeApplied(t, current)

	t.Run("current target genesis", func(t *testing.T) {
		shape, err := appACLCurrentClassifyShape(
			t,
			current,
			transitions,
			currentApplied,
			[]AppACLManifestPersistedV1{currentGenesis},
			"houfeng",
			appACLCurrentTransitionBindings,
			currentPrivileges,
		)
		if err != nil {
			t.Fatal(err)
		}
		if shape.kind != appACLCurrentManifestShapeGenesis ||
			shape.latest.ManifestDigest != currentGenesis.ManifestDigest {
			t.Fatalf("shape = %#v, want current genesis/latest %x", shape, currentGenesis.ManifestDigest)
		}
		if shape.transition != nil {
			t.Fatalf("genesis shape transition = %#v, want nil", shape.transition)
		}
	})

	// Keep this list independent from the production acceptance table.
	// Each case is a published predecessor history that must be recognized by
	// the classifier, rather than a reflection of the implementation registry.
	testChains := []struct {
		name     string
		profiles []appACLCurrentProfileID
	}{
		{name: "P62", profiles: []appACLCurrentProfileID{appACLCurrentProfileP62}},
		{name: "P63", profiles: []appACLCurrentProfileID{appACLCurrentProfileP63}},
		{name: "P64", profiles: []appACLCurrentProfileID{appACLCurrentProfileP64}},
		{name: "P66", profiles: []appACLCurrentProfileID{appACLCurrentProfileP66}},
		{name: "P62-P63", profiles: []appACLCurrentProfileID{appACLCurrentProfileP62, appACLCurrentProfileP63}},
		{name: "P62-P64", profiles: []appACLCurrentProfileID{appACLCurrentProfileP62, appACLCurrentProfileP64}},
		{name: "P62-P66", profiles: []appACLCurrentProfileID{appACLCurrentProfileP62, appACLCurrentProfileP66}},
		{name: "P64-P66", profiles: []appACLCurrentProfileID{appACLCurrentProfileP64, appACLCurrentProfileP66}},
		{name: "P63-P66", profiles: []appACLCurrentProfileID{appACLCurrentProfileP63, appACLCurrentProfileP66}},
		{name: "P62-P64-P66", profiles: []appACLCurrentProfileID{appACLCurrentProfileP62, appACLCurrentProfileP64, appACLCurrentProfileP66}},
		{name: "P62-P63-P66", profiles: []appACLCurrentProfileID{appACLCurrentProfileP62, appACLCurrentProfileP63, appACLCurrentProfileP66}},
		{name: "P67", profiles: []appACLCurrentProfileID{appACLCurrentProfileP67}},
		{name: "P62-P67", profiles: []appACLCurrentProfileID{appACLCurrentProfileP62, appACLCurrentProfileP67}},
		{name: "P64-P67", profiles: []appACLCurrentProfileID{appACLCurrentProfileP64, appACLCurrentProfileP67}},
		{name: "P62-P64-P67", profiles: []appACLCurrentProfileID{appACLCurrentProfileP62, appACLCurrentProfileP64, appACLCurrentProfileP67}},
		{name: "P63-P67", profiles: []appACLCurrentProfileID{appACLCurrentProfileP63, appACLCurrentProfileP67}},
		{name: "P62-P63-P67", profiles: []appACLCurrentProfileID{appACLCurrentProfileP62, appACLCurrentProfileP63, appACLCurrentProfileP67}},
		{name: "P66-P67", profiles: []appACLCurrentProfileID{appACLCurrentProfileP66, appACLCurrentProfileP67}},
		{name: "P62-P66-P67", profiles: []appACLCurrentProfileID{appACLCurrentProfileP62, appACLCurrentProfileP66, appACLCurrentProfileP67}},
		{name: "P64-P66-P67", profiles: []appACLCurrentProfileID{appACLCurrentProfileP64, appACLCurrentProfileP66, appACLCurrentProfileP67}},
		{name: "P62-P64-P66-P67", profiles: []appACLCurrentProfileID{appACLCurrentProfileP62, appACLCurrentProfileP64, appACLCurrentProfileP66, appACLCurrentProfileP67}},
		{name: "P63-P66-P67", profiles: []appACLCurrentProfileID{appACLCurrentProfileP63, appACLCurrentProfileP66, appACLCurrentProfileP67}},
		{name: "P62-P63-P66-P67", profiles: []appACLCurrentProfileID{appACLCurrentProfileP62, appACLCurrentProfileP63, appACLCurrentProfileP66, appACLCurrentProfileP67}},
		{name: "P68", profiles: []appACLCurrentProfileID{appACLCurrentProfileP68}},
		{name: "P62-P68", profiles: []appACLCurrentProfileID{appACLCurrentProfileP62, appACLCurrentProfileP68}},
		{name: "P63-P68", profiles: []appACLCurrentProfileID{appACLCurrentProfileP63, appACLCurrentProfileP68}},
		{name: "P64-P68", profiles: []appACLCurrentProfileID{appACLCurrentProfileP64, appACLCurrentProfileP68}},
		{name: "P66-P68", profiles: []appACLCurrentProfileID{appACLCurrentProfileP66, appACLCurrentProfileP68}},
		{name: "P67-P68", profiles: []appACLCurrentProfileID{appACLCurrentProfileP67, appACLCurrentProfileP68}},
		{name: "P62-P63-P68", profiles: []appACLCurrentProfileID{appACLCurrentProfileP62, appACLCurrentProfileP63, appACLCurrentProfileP68}},
		{name: "P62-P64-P68", profiles: []appACLCurrentProfileID{appACLCurrentProfileP62, appACLCurrentProfileP64, appACLCurrentProfileP68}},
		{name: "P62-P66-P68", profiles: []appACLCurrentProfileID{appACLCurrentProfileP62, appACLCurrentProfileP66, appACLCurrentProfileP68}},
		{name: "P64-P66-P68", profiles: []appACLCurrentProfileID{appACLCurrentProfileP64, appACLCurrentProfileP66, appACLCurrentProfileP68}},
		{name: "P63-P66-P68", profiles: []appACLCurrentProfileID{appACLCurrentProfileP63, appACLCurrentProfileP66, appACLCurrentProfileP68}},
		{name: "P62-P64-P66-P68", profiles: []appACLCurrentProfileID{appACLCurrentProfileP62, appACLCurrentProfileP64, appACLCurrentProfileP66, appACLCurrentProfileP68}},
		{name: "P62-P63-P66-P68", profiles: []appACLCurrentProfileID{appACLCurrentProfileP62, appACLCurrentProfileP63, appACLCurrentProfileP66, appACLCurrentProfileP68}},
		{name: "P62-P67-P68", profiles: []appACLCurrentProfileID{appACLCurrentProfileP62, appACLCurrentProfileP67, appACLCurrentProfileP68}},
		{name: "P64-P67-P68", profiles: []appACLCurrentProfileID{appACLCurrentProfileP64, appACLCurrentProfileP67, appACLCurrentProfileP68}},
		{name: "P62-P64-P67-P68", profiles: []appACLCurrentProfileID{appACLCurrentProfileP62, appACLCurrentProfileP64, appACLCurrentProfileP67, appACLCurrentProfileP68}},
		{name: "P63-P67-P68", profiles: []appACLCurrentProfileID{appACLCurrentProfileP63, appACLCurrentProfileP67, appACLCurrentProfileP68}},
		{name: "P62-P63-P67-P68", profiles: []appACLCurrentProfileID{appACLCurrentProfileP62, appACLCurrentProfileP63, appACLCurrentProfileP67, appACLCurrentProfileP68}},
		{name: "P66-P67-P68", profiles: []appACLCurrentProfileID{appACLCurrentProfileP66, appACLCurrentProfileP67, appACLCurrentProfileP68}},
		{name: "P62-P66-P67-P68", profiles: []appACLCurrentProfileID{appACLCurrentProfileP62, appACLCurrentProfileP66, appACLCurrentProfileP67, appACLCurrentProfileP68}},
		{name: "P64-P66-P67-P68", profiles: []appACLCurrentProfileID{appACLCurrentProfileP64, appACLCurrentProfileP66, appACLCurrentProfileP67, appACLCurrentProfileP68}},
		{name: "P62-P64-P66-P67-P68", profiles: []appACLCurrentProfileID{appACLCurrentProfileP62, appACLCurrentProfileP64, appACLCurrentProfileP66, appACLCurrentProfileP67, appACLCurrentProfileP68}},
		{name: "P63-P66-P67-P68", profiles: []appACLCurrentProfileID{appACLCurrentProfileP63, appACLCurrentProfileP66, appACLCurrentProfileP67, appACLCurrentProfileP68}},
		{name: "P62-P63-P66-P67-P68", profiles: []appACLCurrentProfileID{appACLCurrentProfileP62, appACLCurrentProfileP63, appACLCurrentProfileP66, appACLCurrentProfileP67, appACLCurrentProfileP68}},
	}
	if len(testChains) != 47 {
		t.Fatalf("published predecessor chain cases = %d, want 47", len(testChains))
	}
	allTestChains := append([]struct {
		name     string
		profiles []appACLCurrentProfileID
	}{}, testChains...)
	for _, tc := range testChains {
		allTestChains = append(allTestChains, struct {
			name     string
			profiles []appACLCurrentProfileID
		}{
			name:     "C69-" + tc.name,
			profiles: append(append([]appACLCurrentProfileID(nil), tc.profiles...), appACLCurrentProfileP69),
		})
	}
	allTestChains = append(allTestChains, struct {
		name     string
		profiles []appACLCurrentProfileID
	}{
		name:     "P69",
		profiles: []appACLCurrentProfileID{appACLCurrentProfileP69},
	})
	if len(allTestChains) != 95 {
		t.Fatalf("independent C70 predecessor chain cases = %d, want 95", len(allTestChains))
	}
	c71Chains := append([]struct {
		name     string
		profiles []appACLCurrentProfileID
	}{}, allTestChains...)
	allTestChains = append(allTestChains, struct {
		name     string
		profiles []appACLCurrentProfileID
	}{
		name:     "P70",
		profiles: []appACLCurrentProfileID{appACLCurrentProfileP70},
	})
	for _, tc := range c71Chains {
		allTestChains = append(allTestChains, struct {
			name     string
			profiles []appACLCurrentProfileID
		}{
			name:     "C70-" + tc.name,
			profiles: append(append([]appACLCurrentProfileID(nil), tc.profiles...), appACLCurrentProfileP70),
		})
	}
	if len(allTestChains) != 191 {
		t.Fatalf("independent C71 predecessor chain cases = %d, want 191", len(allTestChains))
	}
	c72Chains := append([]struct {
		name     string
		profiles []appACLCurrentProfileID
	}{}, allTestChains...)
	allTestChains = append(allTestChains, struct {
		name     string
		profiles []appACLCurrentProfileID
	}{
		name:     "P71",
		profiles: []appACLCurrentProfileID{appACLCurrentProfileP71},
	})
	for _, tc := range c72Chains {
		allTestChains = append(allTestChains, struct {
			name     string
			profiles []appACLCurrentProfileID
		}{
			name:     "C71-" + tc.name,
			profiles: append(append([]appACLCurrentProfileID(nil), tc.profiles...), appACLCurrentProfileP71),
		})
	}
	if len(allTestChains) != 383 {
		t.Fatalf("independent C72 predecessor chain cases = %d, want 383", len(allTestChains))
	}
	c73Chains := append([]struct {
		name     string
		profiles []appACLCurrentProfileID
	}{}, allTestChains...)
	allTestChains = append(allTestChains, struct {
		name     string
		profiles []appACLCurrentProfileID
	}{
		name:     "P72",
		profiles: []appACLCurrentProfileID{appACLCurrentProfileP72},
	})
	for _, tc := range c73Chains {
		allTestChains = append(allTestChains, struct {
			name     string
			profiles []appACLCurrentProfileID
		}{
			name:     "C72-" + tc.name,
			profiles: append(append([]appACLCurrentProfileID(nil), tc.profiles...), appACLCurrentProfileP72),
		})
	}
	if len(allTestChains) != 767 {
		t.Fatalf("independent C73 predecessor chain cases = %d, want 767", len(allTestChains))
	}
	c74Chains := append([]struct {
		name     string
		profiles []appACLCurrentProfileID
	}{}, allTestChains...)
	allTestChains = append(allTestChains, struct {
		name     string
		profiles []appACLCurrentProfileID
	}{
		name:     "P73",
		profiles: []appACLCurrentProfileID{appACLCurrentProfileP73},
	})
	for _, tc := range c74Chains {
		allTestChains = append(allTestChains, struct {
			name     string
			profiles []appACLCurrentProfileID
		}{
			name:     "C73-" + tc.name,
			profiles: append(append([]appACLCurrentProfileID(nil), tc.profiles...), appACLCurrentProfileP73),
		})
	}
	if len(allTestChains) != 1535 {
		t.Fatalf("independent C74 predecessor chain cases = %d, want 1535", len(allTestChains))
	}

	c75Chains := append([]struct {
		name     string
		profiles []appACLCurrentProfileID
	}{}, allTestChains...)
	allTestChains = append(allTestChains, struct {
		name     string
		profiles []appACLCurrentProfileID
	}{
		name:     "P74",
		profiles: []appACLCurrentProfileID{appACLCurrentProfileP74},
	})
	for _, tc := range c75Chains {
		allTestChains = append(allTestChains, struct {
			name     string
			profiles []appACLCurrentProfileID
		}{
			name:     "C74-" + tc.name,
			profiles: append(append([]appACLCurrentProfileID(nil), tc.profiles...), appACLCurrentProfileP74),
		})
	}
	if len(allTestChains) != 3071 {
		t.Fatalf("independent C75 predecessor chain cases = %d, want 3071", len(allTestChains))
	}
	c76Chains := append([]struct {
		name     string
		profiles []appACLCurrentProfileID
	}(nil), allTestChains...)
	allTestChains = append(allTestChains, struct {
		name     string
		profiles []appACLCurrentProfileID
	}{
		name:     "P75",
		profiles: []appACLCurrentProfileID{appACLCurrentProfileP75},
	})
	for _, tc := range c76Chains {
		allTestChains = append(allTestChains, struct {
			name     string
			profiles []appACLCurrentProfileID
		}{
			name:     "C75-" + tc.name,
			profiles: append(append([]appACLCurrentProfileID(nil), tc.profiles...), appACLCurrentProfileP75),
		})
	}
	if len(allTestChains) != 6143 {
		t.Fatalf("independent C76 predecessor chain cases = %d, want 6143", len(allTestChains))
	}
	c77Chains := append([]struct {
		name     string
		profiles []appACLCurrentProfileID
	}(nil), allTestChains...)
	allTestChains = append(allTestChains, struct {
		name     string
		profiles []appACLCurrentProfileID
	}{
		name:     "P76",
		profiles: []appACLCurrentProfileID{appACLCurrentProfileP76},
	})
	for _, tc := range c77Chains {
		allTestChains = append(allTestChains, struct {
			name     string
			profiles []appACLCurrentProfileID
		}{
			name:     "C76-" + tc.name,
			profiles: append(append([]appACLCurrentProfileID(nil), tc.profiles...), appACLCurrentProfileP76),
		})
	}
	if len(allTestChains) != 12287 {
		t.Fatalf("independent C77 predecessor chain cases = %d, want 12287", len(allTestChains))
	}
	c78Chains := append([]struct {
		name     string
		profiles []appACLCurrentProfileID
	}(nil), allTestChains...)
	allTestChains = append(allTestChains, struct {
		name     string
		profiles []appACLCurrentProfileID
	}{
		name: "P77", profiles: []appACLCurrentProfileID{appACLCurrentProfileP77},
	})
	for _, tc := range c78Chains {
		allTestChains = append(allTestChains, struct {
			name     string
			profiles []appACLCurrentProfileID
		}{
			name:     "C77-" + tc.name,
			profiles: append(append([]appACLCurrentProfileID(nil), tc.profiles...), appACLCurrentProfileP77),
		})
	}
	if len(allTestChains) != 24575 {
		t.Fatalf("independent C78 predecessor chain cases = %d, want 24575", len(allTestChains))
	}
	c79Chains := append([]struct {
		name     string
		profiles []appACLCurrentProfileID
	}(nil), allTestChains...)
	allTestChains = append(allTestChains, struct {
		name     string
		profiles []appACLCurrentProfileID
	}{
		name: "P78", profiles: []appACLCurrentProfileID{appACLCurrentProfileP78},
	})
	for _, tc := range c79Chains {
		allTestChains = append(allTestChains, struct {
			name     string
			profiles []appACLCurrentProfileID
		}{
			name:     "C78-" + tc.name,
			profiles: append(append([]appACLCurrentProfileID(nil), tc.profiles...), appACLCurrentProfileP78),
		})
	}
	if len(allTestChains) != 49151 {
		t.Fatalf("independent C79 predecessor chain cases = %d, want 49151", len(allTestChains))
	}
	c80Chains := append([]struct {
		name     string
		profiles []appACLCurrentProfileID
	}(nil), allTestChains...)
	allTestChains = append(allTestChains, struct {
		name     string
		profiles []appACLCurrentProfileID
	}{name: "P79", profiles: []appACLCurrentProfileID{appACLCurrentProfileP79}})
	for _, tc := range c80Chains {
		allTestChains = append(allTestChains, struct {
			name     string
			profiles []appACLCurrentProfileID
		}{
			name:     "C79-" + tc.name,
			profiles: append(append([]appACLCurrentProfileID(nil), tc.profiles...), appACLCurrentProfileP79),
		})
	}
	if len(allTestChains) != 98303 {
		t.Fatalf("independent C80 predecessor chain cases = %d, want 98303", len(allTestChains))
	}
	c81Chains := append([]struct {
		name     string
		profiles []appACLCurrentProfileID
	}(nil), allTestChains...)
	allTestChains = append(allTestChains, struct {
		name     string
		profiles []appACLCurrentProfileID
	}{name: "P80", profiles: []appACLCurrentProfileID{appACLCurrentProfileP80}})
	for _, tc := range c81Chains {
		profiles := make([]appACLCurrentProfileID, len(tc.profiles)+1)
		copy(profiles, tc.profiles)
		profiles[len(tc.profiles)] = appACLCurrentProfileP80
		allTestChains = append(allTestChains, struct {
			name     string
			profiles []appACLCurrentProfileID
		}{name: "C80-" + tc.name, profiles: profiles})
	}
	if len(allTestChains) != 196607 {
		t.Fatalf("independent C81 predecessor chain cases = %d, want 196607", len(allTestChains))
	}
	c82Chains := append([]struct {
		name     string
		profiles []appACLCurrentProfileID
	}(nil), allTestChains...)
	allTestChains = append(allTestChains, struct {
		name     string
		profiles []appACLCurrentProfileID
	}{name: "P81", profiles: []appACLCurrentProfileID{appACLCurrentProfileP81}})
	for _, tc := range c82Chains {
		profiles := make([]appACLCurrentProfileID, len(tc.profiles)+1)
		copy(profiles, tc.profiles)
		profiles[len(tc.profiles)] = appACLCurrentProfileP81
		allTestChains = append(allTestChains, struct {
			name     string
			profiles []appACLCurrentProfileID
		}{name: "C81-" + tc.name, profiles: profiles})
	}
	if len(allTestChains) != 393215 {
		t.Fatalf("independent C82 predecessor chain cases = %d, want 393215", len(allTestChains))
	}
	c83Chains := append([]struct {
		name     string
		profiles []appACLCurrentProfileID
	}(nil), allTestChains...)
	allTestChains = append(allTestChains, struct {
		name     string
		profiles []appACLCurrentProfileID
	}{name: "P82", profiles: []appACLCurrentProfileID{appACLCurrentProfileP82}})
	for _, tc := range c83Chains {
		profiles := append(append([]appACLCurrentProfileID(nil), tc.profiles...), appACLCurrentProfileP82)
		allTestChains = append(allTestChains, struct {
			name     string
			profiles []appACLCurrentProfileID
		}{name: "C82-" + tc.name, profiles: profiles})
	}
	if len(allTestChains) != 786431 {
		t.Fatalf("independent C83 predecessor chain cases = %d, want 786431", len(allTestChains))
	}
	if len(allTestChains) != len(appACLCurrentAcceptedPredecessorProfileChains) {
		t.Fatalf("test chain cases = %d, production accepted chains = %d", len(allTestChains), len(appACLCurrentAcceptedPredecessorProfileChains))
	}

	t.Run("independent oracle matches indexed histories", func(t *testing.T) {
		var expected [1 << 15]uint64
		for _, tc := range allTestChains {
			var mask uint32
			for _, profile := range tc.profiles {
				mask |= 1 << (profile - 1)
			}
			bit := uint64(1) << (mask & 63)
			if expected[mask>>6]&bit != 0 {
				t.Fatalf("independent oracle contains duplicate profile subset: %s", tc.name)
			}
			expected[mask>>6] |= bit
			withP83 := mask | (uint32(1) << (appACLCurrentProfileP83 - 1))
			expected[withP83>>6] |= uint64(1) << (withP83 & 63)
			if !appACLCurrentProfileChainAccepted(append(append([]appACLCurrentProfileID(nil), tc.profiles...), appACLCurrentProfileP83)) {
				t.Fatalf("C83 successor history rejected: %s", tc.name)
			}
			if !appACLCurrentProfileChainAccepted(tc.profiles) {
				t.Fatalf("registered history rejected: %s", tc.name)
			}
		}
		p83 := uint32(1) << (appACLCurrentProfileP83 - 1)
		expected[p83>>6] |= uint64(1) << (p83 & 63)
		if !appACLCurrentProfileChainAccepted([]appACLCurrentProfileID{appACLCurrentProfileP83}) {
			t.Fatal("exact C83 predecessor rejected")
		}
		if expected != appACLCurrentAcceptedProfileChainBits {
			t.Fatal("indexed histories differ from independent exhaustive oracle")
		}
		for first := appACLCurrentProfileP62; first <= appACLCurrentProfileP83; first++ {
			for second := appACLCurrentProfileP62; second <= first; second++ {
				if appACLCurrentProfileChainAccepted([]appACLCurrentProfileID{first, second}) {
					t.Fatalf("duplicate or reversed profiles accepted: %d, %d", first, second)
				}
			}
		}
		if appACLCurrentProfileChainAccepted(nil) {
			t.Fatal("empty predecessor history accepted")
		}
	})

	appliedByProfile := make(map[appACLCurrentProfileID][]MigrationChecksumEntry, len(transitions))
	for _, transition := range transitions {
		appliedByProfile[transition.profile] = appACLCurrentShapeApplied(t, transition.predecessor)
	}
	manifestByProfile := make(map[appACLCurrentProfileID]AppACLManifestPersistedV1, len(transitions))
	for _, transition := range transitions {
		manifestByProfile[transition.profile] = appACLCurrentShapeManifest(t, 1, [32]byte{}, transition.predecessor, transition.predecessorPrivilegeBody)
	}

	// The independent oracle above covers every history. Exercise the expensive
	// full chain validator for every profile and legal adjacent pair, every
	// near-maximal history, and every early history followed by the full C83
	// suffix. These cases run as both predecessor and current successor shapes.
	selectedChains := make([]struct {
		name     string
		profiles []appACLCurrentProfileID
	}, 0)
	var singletons, pairs, fullC83Suffixes, nearMaximal int
	for _, tc := range allTestChains {
		profiles := tc.profiles
		fullC83Suffix := len(profiles) >= int(appACLCurrentProfileP82-appACLCurrentProfileP69)+1
		if fullC83Suffix {
			suffix := profiles[len(profiles)-(int(appACLCurrentProfileP82-appACLCurrentProfileP69)+1):]
			for index, profile := range suffix {
				if profile != appACLCurrentProfileP69+appACLCurrentProfileID(index) {
					fullC83Suffix = false
					break
				}
			}
		}
		if len(profiles) == 1 {
			singletons++
		} else if len(profiles) == 2 {
			pairs++
		}
		if fullC83Suffix {
			fullC83Suffixes++
		}
		if len(profiles) >= 18 {
			nearMaximal++
		}
		if len(profiles) <= 2 || fullC83Suffix || len(profiles) >= 18 {
			selectedChains = append(selectedChains, tc)
		}
	}
	if singletons != 20 || pairs != 189 || fullC83Suffixes != 48 || nearMaximal != 39 {
		t.Fatalf("classifier coverage: singletons=%d pairs=%d full C83 suffixes=%d near-maximal=%d", singletons, pairs, fullC83Suffixes, nearMaximal)
	}

	// Adjacent cases share validated immutable prefixes. Only the revision and
	// previous-digest dependent manifest digest needs rebuilding for a suffix.
	sort.Slice(selectedChains, func(i, j int) bool {
		left, right := selectedChains[i].profiles, selectedChains[j].profiles
		for index := 0; index < len(left) && index < len(right); index++ {
			if left[index] != right[index] {
				return left[index] < right[index]
			}
		}
		return len(left) < len(right)
	})
	const shardCount = 32
	for shard := range shardCount {
		t.Run(fmt.Sprintf("shard_%02d", shard), func(t *testing.T) {
			t.Parallel()
			var previousProfiles []appACLCurrentProfileID
			var manifests []AppACLManifestPersistedV1
			for index := shard; index < len(selectedChains); index += shardCount {
				tc := selectedChains[index]
				t.Run(tc.name, func(t *testing.T) {
					shared := 0
					for shared < len(previousProfiles) && shared < len(tc.profiles) && previousProfiles[shared] == tc.profiles[shared] {
						shared++
					}
					manifests = manifests[:shared]
					previous := [32]byte{}
					if shared > 0 {
						previous = manifests[shared-1].ManifestDigest
					}
					for revision := shared; revision < len(tc.profiles); revision++ {
						manifest := manifestByProfile[tc.profiles[revision]]
						manifest.ManifestRevision = uint64(revision + 1)
						manifest.PreviousManifestDigest = previous
						manifest.ManifestDigest = manifest.computedDigest()
						manifests = append(manifests, manifest)
						previous = manifest.ManifestDigest
					}
					previousProfiles = tc.profiles
					lastProfile := tc.profiles[len(tc.profiles)-1]
					appliedPredecessor := appliedByProfile[lastProfile]

					predecessorShape, err := appACLCurrentClassifyShape(
						t,
						current,
						transitions,
						appliedPredecessor,
						manifests,
						"houfeng",
						appACLCurrentTransitionBindings,
						currentPrivileges,
					)
					if err != nil {
						t.Fatalf("classify predecessor: %v", err)
					}
					if predecessorShape.kind != appACLCurrentManifestShapePredecessor ||
						predecessorShape.latest.ManifestDigest != manifests[len(manifests)-1].ManifestDigest ||
						predecessorShape.transition == nil ||
						predecessorShape.transition.profile != lastProfile {
						t.Fatalf(
							"predecessor shape = %#v, want kind %d/latest %x/profile %d",
							predecessorShape,
							appACLCurrentManifestShapePredecessor,
							manifests[len(manifests)-1].ManifestDigest,
							lastProfile,
						)
					}

					successor := currentGenesis
					successor.ManifestRevision = uint64(len(manifests) + 1)
					successor.PreviousManifestDigest = previous
					successor.ManifestDigest = successor.computedDigest()
					successorManifests := append(append([]AppACLManifestPersistedV1(nil), manifests...), successor)
					successorShape, err := appACLCurrentClassifyShape(
						t,
						current,
						transitions,
						currentApplied,
						successorManifests,
						"houfeng",
						appACLCurrentTransitionBindings,
						currentPrivileges,
					)
					if err != nil {
						t.Fatalf("classify C76 successor: %v", err)
					}
					if successorShape.kind != appACLCurrentManifestShapeSuccessor ||
						successorShape.latest.ManifestDigest != successor.ManifestDigest ||
						successorShape.transition == nil ||
						successorShape.transition.profile != lastProfile {
						t.Fatalf(
							"C76 successor shape = %#v, want kind %d/latest %x/profile %d",
							successorShape,
							appACLCurrentManifestShapeSuccessor,
							successor.ManifestDigest,
							lastProfile,
						)
					}
				})
			}
		})
	}
}

func TestClassifyAppACLCurrentManifestShapeThreeProfileDigestChain(t *testing.T) {
	current, err := compileAppACLCurrentSourceContract(migrations.FS, appACLCurrentMigrationFragments)
	if err != nil {
		t.Fatal(err)
	}
	transitions, err := compileAppACLCurrentTransitions(current, appACLCurrentTransitionDefinitions)
	if err != nil {
		t.Fatal(err)
	}
	currentPrivileges, err := appACLCurrentTransitionPrivilegeBody(current)
	if err != nil {
		t.Fatal(err)
	}

	// This legal sparse history is outside the singleton, pair and long-suffix cases.
	profiles := []appACLCurrentProfileID{appACLCurrentProfileP62, appACLCurrentProfileP64, appACLCurrentProfileP68}
	var history []AppACLManifestPersistedV1
	var previous [32]byte
	for _, profile := range profiles {
		transition := appACLCurrentTransitionForProfile(transitions, profile)
		if transition == nil {
			t.Fatalf("missing transition for profile %d", profile)
		}
		manifest := appACLCurrentShapeManifest(t, uint64(len(history)+1), previous, transition.predecessor, transition.predecessorPrivilegeBody)
		history = append(history, manifest)
		previous = manifest.ManifestDigest
	}
	last := appACLCurrentTransitionForProfile(transitions, appACLCurrentProfileP68)
	predecessorApplied := appACLCurrentShapeApplied(t, last.predecessor)
	currentApplied := appACLCurrentShapeApplied(t, current)
	successor := appACLCurrentShapeManifest(t, 4, previous, current, currentPrivileges)
	for _, tc := range []struct {
		name      string
		manifests []AppACLManifestPersistedV1
		applied   []MigrationChecksumEntry
		kind      appACLCurrentManifestShapeKind
	}{
		{"predecessor", history, predecessorApplied, appACLCurrentManifestShapePredecessor},
		{"successor", append(append([]AppACLManifestPersistedV1(nil), history...), successor), currentApplied, appACLCurrentManifestShapeSuccessor},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shape, err := appACLCurrentClassifyShape(t, current, transitions, tc.applied, tc.manifests, "houfeng", appACLCurrentTransitionBindingsV2, currentPrivileges)
			if err != nil || shape.kind != tc.kind || shape.transition == nil || shape.transition.profile != appACLCurrentProfileP68 || shape.latest.ManifestDigest != tc.manifests[len(tc.manifests)-1].ManifestDigest {
				t.Fatalf("shape = %#v, error = %v, want kind %d and P68", shape, err, tc.kind)
			}
		})
	}

	// Recompute later digests so only the link into the intermediate revision is wrong.
	broken := append([]AppACLManifestPersistedV1(nil), history...)
	broken[1].PreviousManifestDigest = [32]byte{1}
	broken[1].ManifestDigest = broken[1].computedDigest()
	broken[2].PreviousManifestDigest = broken[1].ManifestDigest
	broken[2].ManifestDigest = broken[2].computedDigest()
	brokenSuccessor := appACLCurrentShapeManifest(t, 4, broken[2].ManifestDigest, current, currentPrivileges)
	for _, tc := range []struct {
		name      string
		manifests []AppACLManifestPersistedV1
		applied   []MigrationChecksumEntry
	}{
		{"predecessor", broken, predecessorApplied},
		{"successor", append(append([]AppACLManifestPersistedV1(nil), broken...), brokenSuccessor), currentApplied},
	} {
		t.Run("broken intermediate digest/"+tc.name, func(t *testing.T) {
			_, err := appACLCurrentClassifyShape(t, current, transitions, tc.applied, tc.manifests, "houfeng", appACLCurrentTransitionBindingsV2, currentPrivileges)
			if err == nil || errors.Is(err, ErrDevelopmentDatabaseRebuildRequired) {
				t.Fatalf("broken chain error = %v, want retained chain validation error", err)
			}
		})
	}
}

func TestClassifyAppACLCurrentManifestShapeC83AndC84Registries(t *testing.T) {
	c84, err := compileAppACLCurrentSourceContract(migrations.FS, appACLCurrentMigrationFragments)
	if err != nil {
		t.Fatal(err)
	}
	c84Transitions, err := compileAppACLCurrentTransitions(c84, appACLCurrentTransitionDefinitions)
	if err != nil {
		t.Fatal(err)
	}
	p83 := c84Transitions[len(c84Transitions)-1]
	c83 := p83.predecessor
	c83Transitions, err := compileAppACLCurrentTransitions(c83, historicalC83Transitions())
	if err != nil {
		t.Fatal(err)
	}
	p82 := c83Transitions[len(c83Transitions)-1]
	c84Privileges, err := appACLCurrentTransitionPrivilegeBody(c84)
	if err != nil {
		t.Fatal(err)
	}
	c83Privileges := p83.predecessorPrivilegeBody
	p82Manifest := appACLCurrentShapeManifest(t, 1, [32]byte{}, p82.predecessor, p82.predecessorPrivilegeBody)
	c83AfterP82 := appACLCurrentShapeManifest(t, 2, p82Manifest.ManifestDigest, c83, c83Privileges)
	c83Genesis := appACLCurrentShapeManifest(t, 1, [32]byte{}, c83, c83Privileges)
	c84Genesis := appACLCurrentShapeManifest(t, 1, [32]byte{}, c84, c84Privileges)
	c84AfterC83 := appACLCurrentShapeManifest(t, 2, c83Genesis.ManifestDigest, c84, c84Privileges)

	for _, tc := range []struct {
		name        string
		current     appACLCurrentSourceContract
		transitions []appACLCurrentTransition
		applied     appACLCurrentSourceContract
		manifests   []AppACLManifestPersistedV1
		privileges  []byte
		kind        appACLCurrentManifestShapeKind
		profile     appACLCurrentProfileID
	}{
		{"C83 genesis", c83, c83Transitions, c83, []AppACLManifestPersistedV1{c83Genesis}, c83Privileges, appACLCurrentManifestShapeGenesis, 0},
		{"C83 predecessor", c83, c83Transitions, p82.predecessor, []AppACLManifestPersistedV1{p82Manifest}, c83Privileges, appACLCurrentManifestShapePredecessor, appACLCurrentProfileP82},
		{"C83 successor", c83, c83Transitions, c83, []AppACLManifestPersistedV1{p82Manifest, c83AfterP82}, c83Privileges, appACLCurrentManifestShapeSuccessor, appACLCurrentProfileP82},
		{"C84 genesis", c84, c84Transitions, c84, []AppACLManifestPersistedV1{c84Genesis}, c84Privileges, appACLCurrentManifestShapeGenesis, 0},
		{"C84 predecessor", c84, c84Transitions, c83, []AppACLManifestPersistedV1{c83Genesis}, c84Privileges, appACLCurrentManifestShapePredecessor, appACLCurrentProfileP83},
		{"C84 successor", c84, c84Transitions, c84, []AppACLManifestPersistedV1{c83Genesis, c84AfterC83}, c84Privileges, appACLCurrentManifestShapeSuccessor, appACLCurrentProfileP83},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shape, err := appACLCurrentClassifyShape(t, tc.current, tc.transitions, appACLCurrentShapeApplied(t, tc.applied), tc.manifests, "houfeng", appACLCurrentTransitionBindingsV2, tc.privileges)
			if err != nil || shape.kind != tc.kind {
				t.Fatalf("shape = %#v, error = %v, want kind %d", shape, err, tc.kind)
			}
			if tc.profile == 0 {
				if shape.transition != nil {
					t.Fatalf("genesis has transition %#v", shape.transition)
				}
			} else if shape.transition == nil || shape.transition.profile != tc.profile {
				t.Fatalf("shape transition = %#v, want profile %d", shape.transition, tc.profile)
			}
		})
	}

	reordered := append([]appACLCurrentTransition(nil), c84Transitions...)
	reordered[1], reordered[2] = reordered[2], reordered[1]
	duplicate := append([]appACLCurrentTransition(nil), c84Transitions...)
	duplicate[len(duplicate)-1] = duplicate[len(duplicate)-2]
	unsupported := c84
	unsupported.sources.names = append([]string(nil), c84.sources.names...)
	unsupported.sources.names[len(unsupported.sources.names)-1] = "9999_unknown.sql"
	driftedC83 := c83
	driftedC83.sources.canonicalSet = append([]byte(nil), c83.sources.canonicalSet...)
	driftedC83.sources.canonicalSet[0] ^= 1
	for _, tc := range []struct {
		name        string
		current     appACLCurrentSourceContract
		transitions []appACLCurrentTransition
		applied     appACLCurrentSourceContract
		manifest    AppACLManifestPersistedV1
		privileges  []byte
	}{
		{"C84 missing P83", c84, c84Transitions[:len(c84Transitions)-1], c83, c83Genesis, c84Privileges},
		{"C83 with P83", c83, c84Transitions, p82.predecessor, p82Manifest, c83Privileges},
		{"reordered profiles", c84, reordered, c83, c83Genesis, c84Privileges},
		{"duplicate profile", c84, duplicate, c83, c83Genesis, c84Privileges},
		{"unknown head", unsupported, c84Transitions, c83, c83Genesis, c84Privileges},
		{"drifted historical head", driftedC83, c83Transitions, p82.predecessor, p82Manifest, c83Privileges},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := appACLCurrentClassifyShape(t, tc.current, tc.transitions, appACLCurrentShapeApplied(t, tc.applied), []AppACLManifestPersistedV1{tc.manifest}, "houfeng", appACLCurrentTransitionBindingsV2, tc.privileges)
			if !errors.Is(err, ErrDevelopmentDatabaseRebuildRequired) {
				t.Fatalf("registry error = %v, want rebuild-required", err)
			}
		})
	}

	for _, includeP63 := range []bool{false, true} {
		var manifests []AppACLManifestPersistedV1
		var previous [32]byte
		for _, transition := range c84Transitions {
			if !includeP63 && transition.profile == appACLCurrentProfileP63 {
				continue
			}
			manifest := appACLCurrentShapeManifest(t, uint64(len(manifests)+1), previous, transition.predecessor, transition.predecessorPrivilegeBody)
			manifests = append(manifests, manifest)
			previous = manifest.ManifestDigest
		}
		shape, err := appACLCurrentClassifyShape(t, c84, c84Transitions, appACLCurrentShapeApplied(t, c83), manifests, "houfeng", appACLCurrentTransitionBindingsV2, c84Privileges)
		if includeP63 {
			if !errors.Is(err, ErrDevelopmentDatabaseRebuildRequired) {
				t.Fatalf("incompatible 21-profile history error = %v, want rebuild-required", err)
			}
		} else if err != nil || shape.kind != appACLCurrentManifestShapePredecessor || shape.transition == nil || shape.transition.profile != appACLCurrentProfileP83 {
			t.Fatalf("long C84 predecessor shape = %#v, error = %v", shape, err)
		}
	}
}

func TestClassifyAppACLCurrentManifestShapeAcceptsCustomP64Bindings(t *testing.T) {
	current, err := compileAppACLCurrentSourceContract(migrations.FS, appACLCurrentMigrationFragments)
	if err != nil {
		t.Fatal(err)
	}
	transitions, err := compileAppACLCurrentTransitions(current, appACLCurrentTransitionDefinitions)
	if err != nil {
		t.Fatal(err)
	}
	databaseName := "houfeng_profile_test"
	migratorRole := "profile_test_migrator"
	bindings := []AppACLRoleBinding{
		{Subject: AppACLSubjectCenterRuntime, CatalogRole: "profile_test_runtime"},
		{Subject: AppACLSubjectPlatformAdmin, CatalogRole: "profile_test_admin"},
		{Subject: AppACLSubjectRecordDeletionWorker, CatalogRole: "profile_test_worker"},
	}
	p64 := transitions[1]
	oldPrivileges, err := appACLCurrentTransitionPrivilegeBodyFor(p64.predecessor, databaseName, bindings, migratorRole)
	if err != nil {
		t.Fatal(err)
	}
	currentPrivileges, err := appACLCurrentTransitionPrivilegeBodyFor(current, databaseName, bindings, migratorRole)
	if err != nil {
		t.Fatal(err)
	}
	predecessor := appACLCurrentShapeManifestWithMigrator(t, 1, [32]byte{}, p64.predecessor, oldPrivileges, migratorRole)
	successor := appACLCurrentShapeManifestWithMigrator(t, 2, predecessor.ManifestDigest, current, currentPrivileges, migratorRole)

	for _, tc := range []struct {
		name      string
		manifests []AppACLManifestPersistedV1
		want      appACLCurrentManifestShapeKind
	}{
		{
			name:      "custom-name P64 predecessor",
			manifests: []AppACLManifestPersistedV1{predecessor},
			want:      appACLCurrentManifestShapePredecessor,
		},
		{
			name:      "custom-name P64 target successor",
			manifests: []AppACLManifestPersistedV1{predecessor, successor},
			want:      appACLCurrentManifestShapeSuccessor,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shape, err := appACLCurrentClassifyShape(
				t,
				current,
				transitions,
				appACLCurrentShapeApplied(t, func() appACLCurrentSourceContract {
					if len(tc.manifests) == 1 {
						return p64.predecessor
					}
					return current
				}()),
				tc.manifests,
				databaseName,
				bindings,
				currentPrivileges,
			)
			if err != nil {
				t.Fatal(err)
			}
			if shape.kind != tc.want || shape.transition == nil || shape.transition.profile != appACLCurrentProfileP64 {
				t.Fatalf("custom P64 shape = %#v, want kind %d/profile P64", shape, tc.want)
			}
		})
	}
}

func TestClassifyAppACLCurrentManifestShapeRejectsUnregisteredOrMalformedState(t *testing.T) {
	current, err := compileAppACLCurrentSourceContract(migrations.FS, appACLCurrentMigrationFragments)
	if err != nil {
		t.Fatal(err)
	}
	transitions, err := compileAppACLCurrentTransitions(current, appACLCurrentTransitionDefinitions)
	if err != nil {
		t.Fatal(err)
	}
	currentPrivileges, err := appACLCurrentTransitionPrivilegeBody(current)
	if err != nil {
		t.Fatal(err)
	}
	p62, p64, p68 := transitions[0], transitions[1], transitions[5]
	p62Manifest := appACLCurrentShapeManifest(t, 1, [32]byte{}, p62.predecessor, p62.predecessorPrivilegeBody)
	p68Manifest := appACLCurrentShapeManifest(t, 1, [32]byte{}, p68.predecessor, p68.predecessorPrivilegeBody)
	currentApplied := appACLCurrentShapeApplied(t, current)
	currentTarget := appACLCurrentShapeManifest(t, 1, [32]byte{}, current, currentPrivileges)

	t.Run("partial ledger", func(t *testing.T) {
		partial := appACLCurrentShapeApplied(t, p62.predecessor)
		partial = partial[:len(partial)-1]
		_, err := appACLCurrentClassifyShape(t, current, transitions, partial, []AppACLManifestPersistedV1{p62Manifest}, "houfeng", appACLCurrentTransitionBindings, currentPrivileges)
		if err == nil {
			t.Fatal("partial predecessor ledger was admitted")
		}
	})

	t.Run("wrong previous digest", func(t *testing.T) {
		wrong := [32]byte{1}
		successor, buildErr := NewAppACLManifestPersistedV1(2, appACLCurrentTransitionMigrator, wrong, current.sources.canonicalSet, currentPrivileges)
		if buildErr != nil {
			t.Fatal(buildErr)
		}
		_, err := appACLCurrentClassifyShape(t, current, transitions, currentApplied, []AppACLManifestPersistedV1{p62Manifest, successor}, "houfeng", appACLCurrentTransitionBindings, currentPrivileges)
		if err == nil || errors.Is(err, ErrDevelopmentDatabaseRebuildRequired) {
			t.Fatalf("malformed chain error = %v, want retained chain error", err)
		}
	})

	t.Run("unregistered three-entry chain", func(t *testing.T) {
		duplicateP62, buildErr := NewAppACLManifestPersistedV1(2, appACLCurrentTransitionMigrator, p62Manifest.ManifestDigest, p62.predecessor.sources.canonicalSet, p62.predecessorPrivilegeBody)
		if buildErr != nil {
			t.Fatal(buildErr)
		}
		third, buildErr := NewAppACLManifestPersistedV1(3, appACLCurrentTransitionMigrator, duplicateP62.ManifestDigest, current.sources.canonicalSet, currentPrivileges)
		if buildErr != nil {
			t.Fatal(buildErr)
		}
		_, err := appACLCurrentClassifyShape(t, current, transitions, currentApplied, []AppACLManifestPersistedV1{p62Manifest, duplicateP62, third}, "houfeng", appACLCurrentTransitionBindings, currentPrivileges)
		if !errors.Is(err, ErrDevelopmentDatabaseRebuildRequired) {
			t.Fatalf("unregistered three-entry chain error = %v, want rebuild-required", err)
		}
	})
	t.Run("P68 duplicate predecessor", func(t *testing.T) {
		duplicate, buildErr := NewAppACLManifestPersistedV1(
			2,
			appACLCurrentTransitionMigrator,
			p68Manifest.ManifestDigest,
			p68.predecessor.sources.canonicalSet,
			p68.predecessorPrivilegeBody,
		)
		if buildErr != nil {
			t.Fatal(buildErr)
		}
		successor, buildErr := NewAppACLManifestPersistedV1(
			3,
			appACLCurrentTransitionMigrator,
			duplicate.ManifestDigest,
			current.sources.canonicalSet,
			currentPrivileges,
		)
		if buildErr != nil {
			t.Fatal(buildErr)
		}
		_, err := appACLCurrentClassifyShape(
			t,
			current,
			transitions,
			currentApplied,
			[]AppACLManifestPersistedV1{p68Manifest, duplicate, successor},
			"houfeng",
			appACLCurrentTransitionBindings,
			currentPrivileges,
		)
		if !errors.Is(err, ErrDevelopmentDatabaseRebuildRequired) {
			t.Fatalf("duplicate P68 chain error = %v, want rebuild-required", err)
		}
	})

	t.Run("P68 successor has an extra revision", func(t *testing.T) {
		first, buildErr := NewAppACLManifestPersistedV1(
			2,
			appACLCurrentTransitionMigrator,
			p68Manifest.ManifestDigest,
			current.sources.canonicalSet,
			currentPrivileges,
		)
		if buildErr != nil {
			t.Fatal(buildErr)
		}
		second, buildErr := NewAppACLManifestPersistedV1(
			3,
			appACLCurrentTransitionMigrator,
			first.ManifestDigest,
			current.sources.canonicalSet,
			currentPrivileges,
		)
		if buildErr != nil {
			t.Fatal(buildErr)
		}
		_, err := appACLCurrentClassifyShape(
			t,
			current,
			transitions,
			currentApplied,
			[]AppACLManifestPersistedV1{p68Manifest, first, second},
			"houfeng",
			appACLCurrentTransitionBindings,
			currentPrivileges,
		)
		if !errors.Is(err, ErrDevelopmentDatabaseRebuildRequired) {
			t.Fatalf("extra C71 revision error = %v, want rebuild-required", err)
		}
	})

	t.Run("unknown P63-P64-P68 predecessor chain", func(t *testing.T) {
		p63 := transitions[2]
		p63Manifest := appACLCurrentShapeManifest(t, 1, [32]byte{}, p63.predecessor, p63.predecessorPrivilegeBody)
		p64Manifest := appACLCurrentShapeManifest(t, 2, p63Manifest.ManifestDigest, p64.predecessor, p64.predecessorPrivilegeBody)
		p68Manifest := appACLCurrentShapeManifest(t, 3, p64Manifest.ManifestDigest, p68.predecessor, p68.predecessorPrivilegeBody)
		successor := appACLCurrentShapeManifest(t, 4, p68Manifest.ManifestDigest, current, currentPrivileges)
		_, err := appACLCurrentClassifyShape(
			t,
			current,
			transitions,
			currentApplied,
			[]AppACLManifestPersistedV1{p63Manifest, p64Manifest, p68Manifest, successor},
			"houfeng",
			appACLCurrentTransitionBindings,
			currentPrivileges,
		)
		if !errors.Is(err, ErrDevelopmentDatabaseRebuildRequired) {
			t.Fatalf("unknown P63-P64-P68 chain error = %v, want rebuild-required", err)
		}
	})

	for _, tc := range []struct {
		name          string
		first, second appACLCurrentTransition
	}{
		{name: "P64-P63 incompatible profiles", first: p64, second: transitions[2]},
		{name: "P82-P81 reversed profiles", first: transitions[19], second: transitions[18]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := appACLCurrentShapeManifest(t, 1, [32]byte{}, tc.first.predecessor, tc.first.predecessorPrivilegeBody)
			second := appACLCurrentShapeManifest(t, 2, first.ManifestDigest, tc.second.predecessor, tc.second.predecessorPrivilegeBody)
			_, err := appACLCurrentClassifyShape(t, current, transitions, appACLCurrentShapeApplied(t, tc.second.predecessor), []AppACLManifestPersistedV1{first, second}, "houfeng", appACLCurrentTransitionBindings, currentPrivileges)
			if !errors.Is(err, ErrDevelopmentDatabaseRebuildRequired) {
				t.Fatalf("unregistered predecessor chain error = %v, want rebuild-required", err)
			}
		})
	}

	t.Run("P68 predecessor checksum drift", func(t *testing.T) {
		driftedApplied := appACLCurrentShapeApplied(t, p68.predecessor)
		driftedApplied[0].Checksum[0] ^= 0xff
		_, err := appACLCurrentClassifyShape(
			t,
			current,
			transitions,
			driftedApplied,
			[]AppACLManifestPersistedV1{p68Manifest},
			"houfeng",
			appACLCurrentTransitionBindings,
			currentPrivileges,
		)
		if !errors.Is(err, ErrDevelopmentDatabaseRebuildRequired) {
			t.Fatalf("P68 checksum drift error = %v, want rebuild-required", err)
		}
	})

	t.Run("P68 predecessor privilege drift", func(t *testing.T) {
		privilegeSet, parseErr := ParseCanonicalPrivilegeSetBodyV1(p68.predecessorPrivilegeBody)
		if parseErr != nil {
			t.Fatal(parseErr)
		}
		privilegeSet.Privileges = append(privilegeSet.Privileges, AppACLPrivilege{
			Subject:        AppACLSubjectCenterRuntime,
			ObjectClass:    AppACLObjectClassTable,
			SchemaName:     appACLManagedPublicSchemaR1,
			ObjectIdentity: "asset_services",
			Privilege:      AppACLPrivilegeDelete,
		})
		driftedPrivileges, encodeErr := CanonicalPrivilegeSetBodyV1(privilegeSet.RoleBindings, privilegeSet.Privileges)
		if encodeErr != nil {
			t.Fatal(encodeErr)
		}
		drifted, buildErr := NewAppACLManifestPersistedV1(
			1,
			appACLCurrentTransitionMigrator,
			[32]byte{},
			p68.predecessor.sources.canonicalSet,
			driftedPrivileges,
		)
		if buildErr != nil {
			t.Fatal(buildErr)
		}
		_, err := appACLCurrentClassifyShape(
			t,
			current,
			transitions,
			appACLCurrentShapeApplied(t, p68.predecessor),
			[]AppACLManifestPersistedV1{drifted},
			"houfeng",
			appACLCurrentTransitionBindings,
			currentPrivileges,
		)
		if !errors.Is(err, ErrDevelopmentDatabaseRebuildRequired) {
			t.Fatalf("P68 privilege drift error = %v, want rebuild-required", err)
		}
	})

	t.Run("P64 old privilege drift", func(t *testing.T) {
		privilegeSet, parseErr := ParseCanonicalPrivilegeSetBodyV1(p64.predecessorPrivilegeBody)
		if parseErr != nil {
			t.Fatal(parseErr)
		}
		privilegeSet.Privileges = append(privilegeSet.Privileges, AppACLPrivilege{
			Subject:        AppACLSubjectCenterRuntime,
			ObjectClass:    AppACLObjectClassTable,
			SchemaName:     appACLManagedPublicSchemaR1,
			ObjectIdentity: "asset_services",
			Privilege:      AppACLPrivilegeDelete,
		})
		driftedPrivileges, encodeErr := CanonicalPrivilegeSetBodyV1(privilegeSet.RoleBindings, privilegeSet.Privileges)
		if encodeErr != nil {
			t.Fatal(encodeErr)
		}
		drifted, buildErr := NewAppACLManifestPersistedV1(1, appACLCurrentTransitionMigrator, [32]byte{}, p64.predecessor.sources.canonicalSet, driftedPrivileges)
		if buildErr != nil {
			t.Fatal(buildErr)
		}
		_, err := appACLCurrentClassifyShape(t, current, transitions, appACLCurrentShapeApplied(t, p64.predecessor), []AppACLManifestPersistedV1{drifted}, "houfeng", appACLCurrentTransitionBindings, currentPrivileges)
		if !errors.Is(err, ErrDevelopmentDatabaseRebuildRequired) {
			t.Fatalf("P64 predecessor privilege drift error = %v, want rebuild-required", err)
		}
	})

	t.Run("long histories reject privilege drift at every profile", func(t *testing.T) {
		for _, excluded := range []appACLCurrentProfileID{appACLCurrentProfileP63, appACLCurrentProfileP64} {
			var history []appACLCurrentTransition
			for _, transition := range transitions {
				if transition.profile != excluded {
					history = append(history, transition)
				}
			}
			for driftIndex, driftTransition := range history {
				t.Run(fmt.Sprintf("without_%d_profile_%d", excluded, driftTransition.profile), func(t *testing.T) {
					manifests := make([]AppACLManifestPersistedV1, 0, len(history)+1)
					previous := [32]byte{}
					for index, transition := range history {
						privileges := transition.predecessorPrivilegeBody
						if index == driftIndex {
							set, _, parseErr := parseCanonicalPrivilegeSetBodyAnyVersion(privileges)
							if parseErr != nil || len(set.Privileges) == 0 {
								t.Fatalf("parse privilege fixture: %v", parseErr)
							}
							set.Privileges = set.Privileges[:len(set.Privileges)-1]
							var encodeErr error
							privileges, encodeErr = canonicalPrivilegeSetBodyForBindings(set.RoleBindings, set.Privileges)
							if encodeErr != nil {
								t.Fatalf("encode privilege drift: %v", encodeErr)
							}
						}
						manifest := appACLCurrentShapeManifest(t, uint64(index+1), previous, transition.predecessor, privileges)
						manifests = append(manifests, manifest)
						previous = manifest.ManifestDigest
					}
					_, err := appACLCurrentClassifyShape(t, current, transitions, appACLCurrentShapeApplied(t, history[len(history)-1].predecessor), manifests, "houfeng", appACLCurrentTransitionBindings, currentPrivileges)
					if !errors.Is(err, ErrDevelopmentDatabaseRebuildRequired) {
						t.Fatalf("predecessor privilege drift error = %v, want rebuild-required", err)
					}
					successor := appACLCurrentShapeManifest(t, uint64(len(manifests)+1), previous, current, currentPrivileges)
					manifests = append(manifests, successor)
					_, err = appACLCurrentClassifyShape(t, current, transitions, currentApplied, manifests, "houfeng", appACLCurrentTransitionBindings, currentPrivileges)
					if !errors.Is(err, ErrDevelopmentDatabaseRebuildRequired) {
						t.Fatalf("successor privilege drift error = %v, want rebuild-required", err)
					}
				})
			}
		}
	})

	t.Run("unknown migrations beat privilege mismatch", func(t *testing.T) {
		unknownApplied := append([]MigrationChecksumEntry(nil), currentApplied...)
		unknownApplied = append(unknownApplied, MigrationChecksumEntry{Filename: "9999_unknown.sql", Checksum: [32]byte{1}})
		unknownMigrations, buildErr := CanonicalMigrationSetBodyV1(unknownApplied)
		if buildErr != nil {
			t.Fatal(buildErr)
		}
		unknown, buildErr := NewAppACLManifestPersistedV1(
			1,
			appACLCurrentTransitionMigrator,
			[32]byte{},
			unknownMigrations,
			[]byte("different privileges"),
		)
		if buildErr == nil {
			t.Fatal("invalid privilege bytes should be rejected while building manifest")
		}
		unknown, buildErr = NewAppACLManifestPersistedV1(
			1,
			appACLCurrentTransitionMigrator,
			[32]byte{},
			unknownMigrations,
			currentPrivileges,
		)
		if buildErr != nil {
			t.Fatal(buildErr)
		}
		head := &AppACLManifestHeadV1{ManifestRevision: 1, ManifestDigest: unknown.ManifestDigest}
		_, err := classifyAppACLCurrentManifestShape(
			current,
			transitions,
			unknownApplied,
			[]AppACLManifestPersistedV1{unknown},
			head,
			[]byte("different current privileges"),
			appACLCurrentTransitionMigrator,
			"houfeng",
			appACLCurrentTransitionBindings,
		)
		if !errors.Is(err, ErrDevelopmentDatabaseRebuildRequired) {
			t.Fatalf("unknown migration shape error = %v, want rebuild-required before privilege comparison", err)
		}
	})

	t.Run("null head", func(t *testing.T) {
		_, err := classifyAppACLCurrentManifestShape(
			current, transitions, currentApplied, []AppACLManifestPersistedV1{currentTarget}, nil,
			currentPrivileges, appACLCurrentTransitionMigrator, "houfeng", appACLCurrentTransitionBindings,
		)
		if !errors.Is(err, ErrDevelopmentDatabaseRebuildRequired) {
			t.Fatalf("null head error = %v, want rebuild-required", err)
		}
	})
}

func appACLCurrentShapeManifest(
	t *testing.T,
	revision uint64,
	previous [32]byte,
	source appACLCurrentSourceContract,
	privileges []byte,
) AppACLManifestPersistedV1 {
	t.Helper()
	manifest, err := NewAppACLManifestPersistedV1(revision, appACLCurrentTransitionMigrator, previous, source.sources.canonicalSet, privileges)
	if err != nil {
		t.Fatal(err)
	}
	return manifest
}

func appACLCurrentShapeManifestWithMigrator(
	t *testing.T,
	revision uint64,
	previous [32]byte,
	source appACLCurrentSourceContract,
	privileges []byte,
	migratorRole string,
) AppACLManifestPersistedV1 {
	t.Helper()
	manifest, err := NewAppACLManifestPersistedV1(revision, migratorRole, previous, source.sources.canonicalSet, privileges)
	if err != nil {
		t.Fatal(err)
	}
	return manifest
}

func appACLCurrentShapeApplied(t *testing.T, source appACLCurrentSourceContract) []MigrationChecksumEntry {
	t.Helper()
	applied, err := ParseCanonicalMigrationSetBodyV1(source.sources.canonicalSet)
	if err != nil {
		t.Fatal(err)
	}
	return applied
}

func appACLCurrentClassifyShape(
	t *testing.T,
	current appACLCurrentSourceContract,
	transitions []appACLCurrentTransition,
	applied []MigrationChecksumEntry,
	manifests []AppACLManifestPersistedV1,
	databaseName string,
	bindings []AppACLRoleBinding,
	compiledPrivileges []byte,
) (appACLCurrentManifestShape, error) {
	t.Helper()
	latest := manifests[len(manifests)-1]
	head := &AppACLManifestHeadV1{ManifestRevision: latest.ManifestRevision, ManifestDigest: latest.ManifestDigest}
	return classifyAppACLCurrentManifestShape(
		current,
		transitions,
		applied,
		manifests,
		head,
		compiledPrivileges,
		latest.MigratorCatalogRole,
		databaseName,
		bindings,
	)
}
