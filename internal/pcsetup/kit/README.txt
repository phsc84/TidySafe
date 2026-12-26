The Mac kit that tidysafe-pc.exe carries (SPEC 20.3.1, C111). scripts\build-app.ps1 fills this folder
before it builds the PC app: the Mac program bin/tidysafe of the same build, the installer and the
files it needs, and the two example settings. Only this file is tracked; a build without the kit
(go test, go build) says so when the Mac would need it.
