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

// stagingPattern names the folder, in the installation folder, that has the files of the new
// version until they replace those of the installation. Each update makes its own, because a
// folder that is there already can be of the owner, such as the data of the server.
const stagingPattern = ".museion-update-*"

// museionServices are the services that run the image of museion.
var museionServices = []string{"server", "migrate"}

// makeStaging makes the staging folder of this update in dir. Its .env gets the secrets.
// remove removes that folder and nothing else.
func makeStaging(dir string) (staging string, remove func() error, err error) {
	staging, err = os.MkdirTemp(dir, stagingPattern)
	if err != nil {
		return "", nil, fmt.Errorf("create the folder for the new files: %w", err)
	}
	return staging, func() error {
		if err := os.RemoveAll(staging); err != nil {
			return fmt.Errorf("remove the folder of the new files: %w", err)
		}
		return nil
	}, nil
}

// stage writes the compose files that the installation uses, as the new version has them,
// and its .env with the new version to the folder staging. The docker that it returns reads
// those, and the override from where it is.
func (in *installer) stage(ctx context.Context, d docker, staging string) (docker, error) {
	files, err := d.composeFiles(ctx, staging)
	if err != nil {
		return docker{}, err
	}
	if err := copyFile(os.DirFS(d.dir), staging, envFile); err != nil {
		return docker{}, err
	}
	if err := setEnv(staging, map[string]string{versionKey: in.opts.Version}); err != nil {
		return docker{}, err
	}
	// Without the project directory, the paths in the override would start in the staging folder.
	flags := []string{"--project-directory", d.dir, "--env-file", filepath.Join(staging, envFile)}
	for _, path := range files {
		if name := installerFile(d.dir, path); name != "" {
			if err := copyFile(in.opts.Compose, staging, name); err != nil {
				return docker{}, err
			}
			path = filepath.Join(staging, name)
		}
		flags = append(flags, "-f", path)
	}
	return docker{run: d.run, dir: d.dir, files: flags}, nil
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

// checkStaged returns what compose makes of the staged files. It refuses those that compose
// does not take, that would not run the new version, or that have another major version of
// the database than current, the configuration of the installation.
func (in *installer) checkStaged(ctx context.Context, staged docker, current composeConfig) (composeConfig, error) {
	next, ok := staged.readFiles(ctx)
	if !ok || next.images["server"] == "" || next.images["migrate"] == "" {
		return composeConfig{}, errors.New("docker compose cannot use the files of version " + in.opts.Version +
			" with the " + envFile + " and " + overrideFile + " of this folder (its message may have a secret, so it is" +
			" not shown); " + byHand)
	}
	for _, name := range museionServices {
		if image := next.images[name]; imageTag(image) != in.opts.Version {
			return composeConfig{}, fmt.Errorf("the service %s would run the image %s and not version %s, because %s,"+
				" or a second %s in %s, sets it: remove that image or end it with :${%s}, and run this again;"+
				" nothing was changed", name, image, in.opts.Version, overrideFile, versionKey, envFile, versionKey)
		}
	}
	if from, to := current.images["db"], next.images["db"]; majorChanged(from, to) {
		return composeConfig{}, fmt.Errorf("the image of the database would change from %q to %q, which is or may be"+
			" another major version, and that one cannot read the data as it is; %s", from, to, byHand)
	}
	return next, nil
}

// download gets the images of next, the configuration of staged, that are not here yet.
// The containers go on with theirs.
func (in *installer) download(ctx context.Context, staged docker, next composeConfig) error {
	in.out.busy("Downloading the new images, while the server runs")
	if err := staged.pull(ctx, next); err != nil {
		return fmt.Errorf("could not download the new images: %w; nothing was changed, and the server was not"+
			" stopped: run this again to try once more", err)
	}
	in.out.step("Downloaded the new images")
	return nil
}

// pull downloads the images of config, which is what compose makes of the files of d.
func (d docker) pull(ctx context.Context, config composeConfig) error {
	var museion, others []string
	for _, name := range slices.Sorted(maps.Keys(config.images)) {
		image := config.images[name]
		switch {
		case image == "": // it is built
		case !slices.Contains(museionServices, name):
			others = append(others, name)
		case !slices.Contains(museion, image):
			museion = append(museion, image)
		}
	}
	for _, image := range museion {
		// An exact tag never moves: an image that is here is the right one.
		if d.hasImage(ctx, image) {
			continue
		}
		if err := d.run.show(ctx, anyDir, "pull", image); err != nil {
			return err
		}
	}
	// Without a name, compose would pull the images of all services.
	if len(others) == 0 {
		return nil
	}
	return d.run.show(ctx, d.dir, d.compose(append([]string{"pull"}, others...)...)...)
}

// hasImage is false too if docker does not answer: the pull then says why.
func (d docker) hasImage(ctx context.Context, image string) bool {
	_, err := d.run.output(ctx, anyDir, "image", "inspect", "--format", "{{.Id}}", image)
	return err == nil
}
