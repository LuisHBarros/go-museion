package installer

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

// museionServices are the services that run the image of museion.
var museionServices = []string{"server", "migrate"}

// stagedFiles are the files of an update. The docker all reads those of the new version and
// those of the owner, and release only those of the new version.
type stagedFiles struct {
	all, release docker
	installed    []string // the paths of the compose files of the installation
	names        []string // of those, the ones of the installer, which the new version replaces
}

// stage writes the compose files that the installation uses, as the new version has them,
// and its .env with the new version to the folder staging. The files of the owner are read
// from where they are.
func (in *installer) stage(ctx context.Context, d docker, staging string) (stagedFiles, error) {
	files, err := d.composeFiles(ctx, staging)
	if err != nil {
		return stagedFiles{}, err
	}
	if err := copyFile(os.DirFS(d.dir), staging, envFile); err != nil {
		return stagedFiles{}, err
	}
	if err := setEnv(staging, map[string]string{versionKey: in.opts.Version}); err != nil {
		return stagedFiles{}, err
	}
	// The others of the installer only add to this one.
	if err := copyFile(in.opts.Compose, staging, composeFile); err != nil {
		return stagedFiles{}, err
	}
	// Without the project directory, the paths in the override would start in the staging folder.
	flags := []string{"--project-directory", d.dir, "--env-file", filepath.Join(staging, envFile)}
	all, release := slices.Clone(flags), slices.Concat(flags, []string{"-f", filepath.Join(staging, composeFile)})
	var names []string
	for _, path := range files {
		if name := installerFile(d.dir, path); name != "" {
			names = append(names, name)
			if err := copyFile(in.opts.Compose, staging, name); err != nil {
				return stagedFiles{}, err
			}
			path = filepath.Join(staging, name)
			if name != composeFile {
				release = append(release, "-f", path)
			}
		} else if err := d.checkOwnerFile(ctx, staging, path); err != nil {
			return stagedFiles{}, err
		}
		all = append(all, "-f", path)
	}
	return stagedFiles{
		all:       docker{run: d.run, dir: d.dir, files: all},
		release:   docker{run: d.run, dir: d.dir, files: release},
		installed: files,
		names:     names,
	}, nil
}

// installerFile is the name of the compose file of the installer in dir that path leads to,
// however it is written, or "".
func installerFile(dir, path string) string {
	file, err := os.Stat(path)
	if err != nil {
		return "" // compose then says that it is missing
	}
	for _, name := range []string{composeFile, postgresFile, mysqlFile, rustfsFile} {
		own, err := os.Stat(filepath.Join(dir, name))
		if err == nil && os.SameFile(file, own) {
			return name
		}
	}
	return ""
}

// checkStaged returns the images to download for the staged files. It refuses those that
// compose does not take, that would not run the new version, or that have another major
// version of the database than current, the configuration of the installation.
func (in *installer) checkStaged(ctx context.Context, staged stagedFiles, current composeConfig) (downloads, error) {
	release, releaseOK := staged.release.readFiles(ctx)
	next, ok := staged.all.readFiles(ctx)
	if !ok || !releaseOK || next.images["server"] == "" || next.images["migrate"] == "" {
		return downloads{}, errors.New("docker compose cannot use the files of version " + in.opts.Version +
			" with the " + envFile + " and " + overrideFile + " of this folder (its message may have a secret, so it is" +
			" not shown); " + byHand)
	}
	for _, name := range museionServices {
		if image := next.images[name]; imageTag(image) != in.opts.Version {
			return downloads{}, fmt.Errorf("the service %s would run the image %s and not version %s, because %s,"+
				" or a second %s in %s, sets it: remove that image or end it with :${%s}, and run this again;"+
				" nothing was changed", name, image, in.opts.Version, overrideFile, versionKey, envFile, versionKey)
		}
	}
	if from, to := current.images["db"], next.images["db"]; majorChanged(from, to) {
		return downloads{}, fmt.Errorf("the image of the database would change from %q to %q, which is or may be"+
			" another major version, and that one cannot read the data as it is; %s", from, to, byHand)
	}
	return imagesToGet(current, release, next), nil
}

// downloads are the images that an update gets.
type downloads struct {
	exact    []string // those with the version, which never change
	services []string // of the release, whose tags can move to a newer image
}

// imagesToGet are the images of next that the installation needs and may not have. release
// is what the files of the new version say without those of the owner. An image of the owner
// that stays the same is here, or can be only here. One that a service builds is in no
// registry, also for the other services that run it: up builds it for all of them.
func imagesToGet(current, release, next composeConfig) downloads {
	built := map[string]bool{}
	for name, image := range next.images {
		if next.built[name] {
			built[image] = true
		}
	}
	var get downloads
	for _, name := range slices.Sorted(maps.Keys(next.images)) {
		image := next.images[name]
		switch {
		case image == "" || built[image]:
		case slices.Contains(museionServices, name) || image != current.images[name] && image != release.images[name]:
			if !slices.Contains(get.exact, image) {
				get.exact = append(get.exact, image)
			}
		case image == release.images[name]:
			get.services = append(get.services, name)
		}
	}
	return get
}

// download gets the images that are not here yet. The containers go on with theirs.
func (in *installer) download(ctx context.Context, d docker, images downloads) error {
	in.out.busy("Downloading the new images; the containers go on with theirs")
	if err := d.pull(ctx, images); err != nil {
		return fmt.Errorf("could not download the new images: %w; nothing was changed, and no container was"+
			" stopped: run this again to try once more", err)
	}
	in.out.step("Downloaded the new images")
	return nil
}

func (d docker) pull(ctx context.Context, images downloads) error {
	for _, image := range images.exact {
		if d.hasImage(ctx, image) {
			continue
		}
		if err := d.run.show(ctx, anyDir, "pull", image); err != nil {
			return err
		}
	}
	// Without a name, compose would pull the images of all services.
	if len(images.services) == 0 {
		return nil
	}
	return d.run.show(ctx, d.dir, d.compose(append([]string{"pull"}, images.services...)...)...)
}

// hasImage is false too if docker does not answer: the pull then says why.
func (d docker) hasImage(ctx context.Context, image string) bool {
	_, err := d.run.output(ctx, anyDir, "image", "inspect", "--format", "{{.Id}}", image)
	return err == nil
}
