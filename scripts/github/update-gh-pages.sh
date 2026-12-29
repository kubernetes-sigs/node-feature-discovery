#!/bin/bash -e
set -o pipefail

this=`basename $0`

usage () {
cat << EOF
Usage: $this [-h] [-a] [-b TARBALL | -s TARBALL] [-p REMOTE] [SITE_SUBDIR]

Options:
  -h         show this help and exit
  -a         amend (with --reset-author) instead of creating a new commit
  -b TARBALL only build the site into TARBALL, do not update gh-pages
  -s TARBALL update gh-pages with the site from TARBALL, do not build it
  -p REMOTE  do git push to remote repo
EOF
}

# Helper function for detecting available versions from the current directory
create_versions_js() {
    local _baseurl="/node-feature-discovery"

    echo -e "function getVersionListItems() {\n  return ["
    # 'stable' is a symlink pointing to the latest version
    [ -f stable ] && echo "    { name: 'stable', url: '$_baseurl/stable' },"
    for f in `ls -d */  | tr -d /` ; do
        if [ -f "$f/index.html" ]; then
            echo "    { name: '$f', url: '$_baseurl/$f' },"
        fi
    done
    echo -e "  ];\n}"
}

#
# Argument parsing
#
while getopts "hab:p:s:" opt; do
    case $opt in
        h)  usage
            exit 0
            ;;
        a)  amend="--amend --reset-author"
            ;;
        b)  build_tarball="$OPTARG"
            ;;
        p)  push_remote="$OPTARG"
            ;;
        s)  site_tarball="$OPTARG"
            ;;
        *)  usage
            exit 1
            ;;
    esac
done
shift "$((OPTIND - 1))"

site_subdir="$1"

# Check that no extra args were provided
if [ $# -gt 1 ]; then
    echo "ERROR: extra positional arguments: $@"
    usage
    exit 1
fi

#
# Build the documentation
#
build_dir="docs/_site"
if [ -n "$build_tarball" ]; then
    mkdir "$build_dir"

    # Drop build output on exit
    trap 'rm -rf "$build_dir"' EXIT
else
    echo "Creating new Git worktree at $build_dir"
    git worktree add "$build_dir" gh-pages

    # Drop worktree on exit
    trap "echo 'Removing Git worktree $build_dir'; git worktree remove '$build_dir'" EXIT
fi

# Parse subdir name from GITHUB_REF
if [ -z "$site_subdir" ]; then
    case "$GITHUB_REF" in
        refs/tags/*)
            _base_ref=${GITHUB_REF#refs/tags/}
            ;;
        refs/heads/*)
            _base_ref=${GITHUB_REF#refs/heads/}
            ;;
        *) _base_ref=
    esac
    echo "Parsed baseref: '$_base_ref'"

    case "$GITHUB_REF" in
        refs/tags/v*)
            _version=${GITHUB_REF#refs/tags/v}
            ;;
        refs/heads/release-*)
            _version=${GITHUB_REF#refs/heads/release-}
            ;;
        *) _version=
    esac
    echo "Detected version: '$_version'"

    _version=`echo -n $_version | sed -nE s'!^([0-9]+\.[0-9]+).*$!\1!p'`

    # User version as the subdir
    site_subdir=${_version:+v$_version}
    # Fallback to base-ref i.e. name of the branch or tag
    site_subdir=${site_subdir:-$_base_ref}
fi

# Default to 'master' if no subdir was given and we couldn't parse
# it
site_subdir=${site_subdir:-master}

# Check if this ref is for a released version
if [ "$site_subdir" != "master" ]; then
    _base_tag=`git describe --abbrev=0 --match "v*" || :`
    case "$_base_tag" in
        $site_subdir*)
            ;;
        *)
            echo "Not a released version. Parsed release branch is $site_subdir but based on tag $_base_tag. Stopping here."
            echo "SHA `git describe` (`git rev-parse --match 'v*' HEAD`)"
            exit 0
            ;;
    esac
fi

echo "Updating site subdir: '$site_subdir'"

if [ -n "$site_tarball" ]; then
    # The site is plain files only: refuse links and nested Git repositories
    _content=$(tar -tvf "$site_tarball")
    if grep -E '^[^-d]|[ /]\.git(/|$)' <<< "$_content"; then
        echo "ERROR: unexpected content in $site_tarball"
        exit 1
    fi

    # Replace the old version of the site
    rm -rf "$build_dir/${site_subdir:?}"
    mkdir "$build_dir/$site_subdir"
    tar -xf "$site_tarball" -C "$build_dir/$site_subdir"
else
    export SITE_DESTDIR="_site/$site_subdir"
    export SITE_BASEURL="/node-feature-discovery/$site_subdir"
    export JEKYLL_ENV=production
    make site-build
fi

# A tarball keeps the file modes, plain workflow artifacts do not
if [ -n "$build_tarball" ]; then
    tar -cf "$build_tarball" -C "$build_dir/$site_subdir" .
    exit 0
fi

#
# Update gh-pages branch
#
if [ -n "$_GIT_TAG" ]; then
    commit_hash=${GIT_TAG:10}
else
    commit_hash=`git describe --tags --dirty --always --match "v*"`
fi

# Sync OWNERS file from master branch
if [ "$GITHUB_REF" = "refs/heads/master" ]; then
    cp OWNERS "$build_dir"/OWNERS
fi

# Switch to work in the gh-pages worktree
pushd "$build_dir" > /dev/null

_stable=`(ls -d1 v*/ || :) | sort -V | tail -n1`
[ -n "$_stable" ] && ln -sfT "$_stable" stable

# Detect existing versions from the gh-pages branch
create_versions_js > versions.js

# Create index.html
cat > index.html << EOF
<meta http-equiv="refresh" content="0; URL='stable/'"/>
EOF

# Update Helm repo
mkdir -p charts
pushd charts > /dev/null
popd > /dev/null

# Check if there were any changes in the repo
if [ -z "`git status --short`" ]; then
    echo "No new content, gh-pages branch already up-to-date"
    exit 0
fi

# Create a new commit
commit_msg=`echo -e "Update documentation for $site_subdir\n\nAuto-generated from $commit_hash by '$this'"`

echo "Committing changes..."
git add .
git commit $amend -m "$commit_msg"

popd > /dev/null

echo "gh-pages branch successfully updated"

if [ -n "$push_remote" ]; then
    echo "Pushing gh-pages to $push_remote"
    git push ${amend+-f} "$push_remote" gh-pages
fi
