package bundle

// proceduralFlags returns every use of Procedural "RunProgram" or "DynamicLoad" in the RIB
// files, each file once: in the scene files and in every archive they read, whether orender
// reads the archive in place or at render time. A Procedural "DelayedReadArchive" is an archive,
// not a flagged procedural. The kind is compared exactly, as orender's own strcmp is.
func proceduralFlags(ribs []*ribFile) []ProceduralFlag {
	var out []ProceduralFlag
	for _, file := range ribs {
		for _, st := range file.statements {
			if st.Name != "Procedural" {
				continue
			}
			args := stringArguments(st)
			if len(args) == 0 {
				continue
			}
			if kind := args[0].Text; kind == KindRunProgram || kind == KindDynamicLoad {
				out = append(out, ProceduralFlag{Kind: kind, File: file.path, Line: st.Line, Statement: statementText(st)})
			}
		}
	}
	return MergeProcedurals(out)
}
