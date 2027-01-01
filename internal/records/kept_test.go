package records

import (
	"reflect"
	"testing"
)

// keptTrace: a decision in main sent i1, a record step in main lists i2 and i3, and a record step in a
// called frame lists i4; i5 is in no step.
func keptTrace(actual string) Trace {
	return Trace{
		ImageStore: &ImageStorage{Wanted: ImageStorageStored, Actual: actual},
		Images:     []ImageEntry{{ID: "i1"}, {ID: "i2"}, {ID: "i3"}, {ID: "i4"}, {ID: "i5"}},
		Main: Frame{Blueprint: mainBP, Steps: []Step{
			{NodeID: "d1", Kind: "decision", Decision: &DecisionStep{Images: &DecisionImages{Sent: []SentImage{{Ref: "m1", Image: "i1"}}}}},
			{NodeID: "r1", Kind: "record_sink", Record: &StepRecord{Images: []string{"i2", "i3"}}},
			callStep("c1", CallReturned, &Frame{Blueprint: adBP, Steps: []Step{
				{NodeID: "r2", Kind: "record_sink", Record: &StepRecord{SubjectMissing: true, Images: []string{"i4"}}},
			}}),
		}},
	}
}

func TestKeptImagesHoldsWhatDecisionsSentAndWhatRecordStepsList(t *testing.T) {
	got := keptTrace(ImageStorageStored).KeptImages()

	want := map[string]bool{"i1": true, "i2": true, "i3": true, "i4": true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("kept %v, want %v", got, want)
	}
}

func TestKeptImagesIsEmptyWhenTheStorageActuallyUsedIsMetadata(t *testing.T) {
	got := keptTrace(ImageStorageMetadata).KeptImages()

	if want := (map[string]bool{}); !reflect.DeepEqual(got, want) {
		t.Fatalf("kept %v, want %v", got, want)
	}
}
