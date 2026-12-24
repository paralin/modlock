package entity

import "github.com/paralin/modlock/src/host_app/dump"

// everyEntity is the class that accepts the inputs every entity accepts.
const everyEntity = "CBaseEntity"

// readEntities reads entities.json and survey.json from a game dump directory:
// the designer names, their data descriptions and the classes' inputs.
func (g *Game) readEntities(dir string, s *schema) error {
	// Decode the dump and learn which names live.
	var dumped dump.Entities
	if err := readDump(dir, "entities.json", &dumped); err != nil {
		return err
	}
	lived, err := readSurvey(dir)
	if err != nil {
		return err
	}

	// Index the classes and the data descriptions.
	classes := make(map[string]*Class, len(g.Classes))
	for _, c := range g.Classes {
		classes[c.Name] = c
	}
	keys := &keyMapReader{schema: s, dumped: map[string]*dump.DataMap{}, resolved: map[string]*KeyMap{}}
	for _, m := range dumped.GetDataMaps() {
		keys.dumped[m.GetName()] = m
	}

	// Keep each designer name that lived, whose class the libraries have and that
	// has a data description, which leaves out the root.
	implements := map[string]*Class{"": classes[everyEntity]}
	for _, d := range dumped.GetClasses() {
		name, c := d.GetDesignerName(), classes[d.GetClassName()]
		implements[name] = c
		subclass, ok := lived[name]
		if ok && c != nil && d.GetDataMap() != "" && identifier.MatchString(name) {
			g.Designers = append(g.Designers, &Designer{Name: name, Class: c.Name, Keys: keys.resolve(d.GetDataMap()), Subclass: subclass})
		}
	}
	g.KeyMaps = keys.ordered

	// File each input under its class, once by name.
	filed := map[string]bool{}
	for _, d := range dumped.GetInputs() {
		c, in := implements[d.GetEntity()], readInput(d)
		if c == nil || in == nil || filed[c.Name+"."+in.Name] {
			continue
		}
		filed[c.Name+"."+in.Name] = true
		c.Inputs = append(c.Inputs, in)
	}
	return nil
}

// readSurvey reads survey.json from a game dump directory and maps each designer
// name an entity of survived to the subclass it needs, empty when the name lived
// without one.
func readSurvey(dir string) (map[string]string, error) {
	// Decode the survey.
	var survey dump.Survey
	if err := readDump(dir, "survey.json", &survey); err != nil {
		return nil, err
	}

	// A name's construction without a subclass sorts first, so a name that lives
	// alone needs no subclass.
	lived := map[string]string{}
	for _, c := range survey.GetConstructions() {
		_, seen := lived[c.GetDesignerName()]
		if !seen && c.GetStatus() == dump.ConstructionStatus_CONSTRUCTION_STATUS_ALIVE {
			lived[c.GetDesignerName()] = c.GetSubclass()
		}
	}
	return lived, nil
}
