package main

// These helpers run an object through a CRD's own schema, with the validators
// and the CEL rules of the API server, so a test sees what `kubectl apply`
// answers.

import (
	"os"
	"testing"

	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/install"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	crdvalidation "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/validation"
	structuralschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	celschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema/cel"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/listtype"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/pruning"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/validation"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation/field"
	celconfig "k8s.io/apiserver/pkg/apis/cel"
	"sigs.k8s.io/yaml"
)

const catalogsCRD = "deploy/catalogs-crd.yaml"

// The CRD of one file, in the form that the API server works on.
func loadCRD(t *testing.T, path string) *apiextensions.CustomResourceDefinition {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	crd := &apiextensionsv1.CustomResourceDefinition{}
	if err := yaml.UnmarshalStrict(raw, crd); err != nil {
		t.Fatalf("decoding %s: %v", path, err)
	}
	scheme := runtime.NewScheme()
	install.Install(scheme)
	scheme.Default(crd)
	internal := &apiextensions.CustomResourceDefinition{}
	if err := scheme.Convert(crd, internal, nil); err != nil {
		t.Fatalf("converting %s: %v", path, err)
	}
	return internal
}

// The errors that the API server refuses an object with. An unknown field is
// one of them, as kubectl reports it.
func objectErrors(t *testing.T, path string, object map[string]any) field.ErrorList {
	t.Helper()
	crd := loadCRD(t, path)
	schema := crd.Spec.Validation
	if schema == nil {
		schema = crd.Spec.Versions[0].Schema
	}
	validator, _, err := validation.NewSchemaValidator(schema.OpenAPIV3Schema)
	if err != nil {
		t.Fatalf("building the validator of %s: %v", path, err)
	}
	errs := validation.ValidateCustomResource(nil, object, validator)
	structural, err := structuralschema.NewStructural(schema.OpenAPIV3Schema)
	if err != nil {
		t.Fatalf("building the structural schema of %s: %v", path, err)
	}
	errs = append(errs, listtype.ValidateListSetsAndMaps(nil, structural, object)...)
	broken, _ := celschema.NewValidator(structural, true, celconfig.PerCallLimit).
		Validate(t.Context(), nil, structural, object, nil, celconfig.RuntimeCELCostBudget)
	errs = append(errs, broken...)
	unknown := pruning.PruneWithOptions(runtime.DeepCopyJSON(object), structural, true,
		structuralschema.UnknownFieldPathOptions{TrackUnknownFieldPaths: true})
	for _, name := range unknown {
		errs = append(errs, field.Invalid(field.NewPath(name), nil, "unknown field"))
	}
	return errs
}

// The API server refuses a CRD with a mistake in its own schema, such as a
// CEL rule whose worst case costs too much.
func TestTheAPIServerAcceptsTheCatalogCRD(t *testing.T) {
	crd := loadCRD(t, catalogsCRD)
	// The API server fills in storedVersions when it stores the CRD.
	crd.Status.StoredVersions = []string{"v1alpha1"}

	if errs := crdvalidation.ValidateCustomResourceDefinition(t.Context(), crd); len(errs) > 0 {
		t.Errorf("the API server would refuse %s: %v", catalogsCRD, errs)
	}
}
