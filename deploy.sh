#!/usr/bin/env bash

set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")"

# Keep plugins in dependency order: deploy providers before consumers, and preserve this when adding dependencies.
plugins=(statistics google-groups team-channels identity translator digest message-utilities moderation notifications fohseriet admin-dashboard)

usage() {
    echo "Usage: $0 <plugin|all>"
    echo "Plugins: ${plugins[*]}"
    echo "Use 'all' to deploy every plugin sequentially."
}

if [ "$#" -ne 1 ]; then
    usage >&2
    exit 2
fi

target="$1"
if [ "$target" = "all" ]; then
    deploy_plugins=("${plugins[@]}")
else
    valid_target=false
    for plugin in "${plugins[@]}"; do
        if [ "$target" = "$plugin" ]; then
            valid_target=true
            break
        fi
    done
    if [ "$valid_target" != true ]; then
        usage >&2
        exit 2
    fi
    deploy_plugins=("$target")
fi

required_node_version=$(<.nvmrc)
if ! command -v node >/dev/null 2>&1 || [ "$(node --version)" != "v$required_node_version" ]; then
    echo "Please use Node.js v$required_node_version from .nvmrc" >&2
    exit 1
fi

source ./set_secret.sh
: "${MM_SERVER_SSH_NAME:?Set MM_SERVER_SSH_NAME in set_secret.sh}"
: "${MM_SERVICESETTINGS_SITEURL:?Set MM_SERVICESETTINGS_SITEURL in set_secret.sh}"
server_ssh_name="$MM_SERVER_SSH_NAME"
max_file_size_command="/opt/mattermost/bin/mmctl config"
old_size=$(ssh "$server_ssh_name" "$max_file_size_command get FileSettings.MaxFileSize --local")
case "$old_size" in
    ''|*[!0-9]*)
        echo "Unexpected FileSettings.MaxFileSize value: $old_size" >&2
        exit 1
        ;;
esac

max_file_size_changed=false
restore_max_file_size() {
    local exit_status=$?
    trap - EXIT
    if [ "$max_file_size_changed" = true ]; then
        echo "Restoring original value of max file upload: $old_size"
        if ! ssh "$server_ssh_name" "$max_file_size_command set FileSettings.MaxFileSize $old_size --local"; then
            echo "Failed to restore FileSettings.MaxFileSize" >&2
            exit_status=1
        fi
    fi
    exit "$exit_status"
}
trap restore_max_file_size EXIT

echo "Saved original value of max file upload: $old_size"
max_file_size_changed=true
ssh "$server_ssh_name" "$max_file_size_command set FileSettings.MaxFileSize 268435456 --local"

deploy_plugin() {
    local plugin="$1"
    local plugin_dir="plugins/$plugin"
    local plugin_id
    local version
    local bundle

    plugin_id=$(sed -nE 's/^[[:space:]]*"id":[[:space:]]*"([^"]*)".*/\1/p' "$plugin_dir/plugin.json" | head -n 1)
    version=$(sed -nE 's/^[[:space:]]*"version":[[:space:]]*"([^"]*)".*/\1/p' "$plugin_dir/plugin.json" | head -n 1)
    if [ -z "$plugin_id" ] || [ -z "$version" ]; then
        echo "Could not read plugin id and version from $plugin_dir/plugin.json" >&2
        return 1
    fi

    bundle="$plugin_dir/dist/$plugin_id-$version.tar.gz"
    echo "Building and deploying $plugin ($plugin_id)"
    make -C "$plugin_dir" dist
    if [ ! -f "$bundle" ]; then
        echo "Expected plugin bundle was not created: $bundle" >&2
        return 1
    fi
    go run ./build/pluginctl deploy "$plugin_id" "$bundle"
}

for plugin in "${deploy_plugins[@]}"; do
    deploy_plugin "$plugin"
done
