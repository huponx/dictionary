package audit

import (
	"testing"

	"github.com/huponx/gocommon/auditclient"
	dictionaryv1 "github.com/huponx/protogen/go/dictionary/v1"
)

func TestRulesAreValid(t *testing.T) {
	if err := auditclient.Validate(Rules, dictionaryv1.File_dictionary_v1_dictionary_proto); err != nil {
		t.Fatal(err)
	}
}
