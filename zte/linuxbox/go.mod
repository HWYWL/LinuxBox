module github.com/HWYWL/LinuxBox/zte/linuxbox

go 1.26.0

require (
	github.com/HWYWL/LinuxBox/zte/linuxbox-dashboard v0.0.0
	github.com/HWYWL/LinuxBox/zte/linuxbox-filemgr v0.0.0
	github.com/HWYWL/LinuxBox/zte/linuxbox-jobs v0.0.0
	github.com/HWYWL/LinuxBox/zte/linuxbox-runtime v0.0.0
	github.com/HWYWL/LinuxBox/zte/linuxbox-subsys v0.0.0
	github.com/HWYWL/LinuxBox/zte/linuxbox-terminal v0.0.0
)

require (
	github.com/andybalholm/brotli v1.3.0 // indirect
	github.com/bodgit/plumbing v1.3.0 // indirect
	github.com/bodgit/sevenzip v1.6.7 // indirect
	github.com/bodgit/windows v1.0.1 // indirect
	github.com/hashicorp/golang-lru/v2 v2.0.7 // indirect
	github.com/klauspost/compress v1.21.0 // indirect
	github.com/nwaples/rardecode/v2 v2.4.7 // indirect
	github.com/pierrec/lz4/v4 v4.2.0 // indirect
	github.com/spf13/afero v1.16.1 // indirect
	github.com/stangelandcl/ppmd v0.1.1 // indirect
	github.com/ulikunitz/xz v0.5.18 // indirect
	go4.org v0.0.0-20261028031214-ed6929a230fe // indirect
	golang.org/x/text v0.45.0 // indirect
)

replace (
	github.com/HWYWL/LinuxBox/zte/linuxbox-dashboard => ../linuxbox-dashboard
	github.com/HWYWL/LinuxBox/zte/linuxbox-filemgr => ../linuxbox-filemgr
	github.com/HWYWL/LinuxBox/zte/linuxbox-jobs => ../linuxbox-jobs
	github.com/HWYWL/LinuxBox/zte/linuxbox-runtime => ../linuxbox-runtime
	github.com/HWYWL/LinuxBox/zte/linuxbox-subsys => ../linuxbox-subsys
	github.com/HWYWL/LinuxBox/zte/linuxbox-terminal => ../linuxbox-terminal
)
