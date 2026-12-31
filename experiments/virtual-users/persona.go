// Package virtualusers는 로컬 모델이 흉내 낸 가상 고객으로 데모 상점을 써 보는 실험(#16)이다.
package virtualusers

import (
	_ "embed"
	"errors"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/ai-workkit/ui-qa/judge"
)

const maxSteps = 50

//go:embed personas.yaml
var personasFile []byte

// Persona는 가상 고객 한 명이다.
type Persona struct {
	ID       string `yaml:"id"`
	Who      string `yaml:"who"`
	Goal     string `yaml:"goal"`
	MaxSteps int    `yaml:"max_steps"`
}

// Personas는 personas.yaml의 가상 고객이다.
func Personas() ([]Persona, error) { return parsePersonas(personasFile) }

func parsePersonas(data []byte) ([]Persona, error) {
	var file struct {
		Version  int       `yaml:"version"`
		Personas []Persona `yaml:"personas"`
	}
	if err := yaml.Load(data, &file, yaml.WithKnownFields()); err != nil {
		return nil, err
	}
	var errs []error
	if file.Version != 1 {
		errs = append(errs, fmt.Errorf("version은 1, 받은 것 %d", file.Version))
	}
	if len(file.Personas) == 0 {
		errs = append(errs, errors.New("personas가 비어 있음"))
	}
	seen := map[string]bool{}
	for i, p := range file.Personas {
		if !judge.ValidID(p.ID) || seen[p.ID] {
			errs = append(errs, fmt.Errorf("%d번째: id %q의 형식이 다르거나 겹침", i+1, p.ID))
		}
		seen[p.ID] = true
		if strings.TrimSpace(p.Who) == "" || strings.TrimSpace(p.Goal) == "" {
			errs = append(errs, fmt.Errorf("%d번째: who와 goal은 필수", i+1))
		}
		if p.MaxSteps < 1 || p.MaxSteps > maxSteps {
			errs = append(errs, fmt.Errorf("%d번째: max_steps는 1~%d, 받은 것 %d", i+1, maxSteps, p.MaxSteps))
		}
	}
	return file.Personas, errors.Join(errs...)
}
