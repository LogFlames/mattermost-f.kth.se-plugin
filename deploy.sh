#!/usr/bin/env bash

set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")"

# Keep plugins in dependency order: deploy providers before consumers, and preserve this when adding dependencies.
plugins=(statistics google-groups default-channels keycloak translator digest general moderation notifications fohseriet bot-settings admin-dashboard)

usage() {
    echo "Usage: $0 [--local] <plugin|all>"
    echo "Use --local to deploy to the Docker Mattermost server configured in set_secret.local.sh."
    echo "Plugins: ${plugins[*]}"
    echo "Use 'all' to deploy every plugin sequentially."
}

local_deploy=false
if [ "$#" -eq 2 ] && [ "$1" = "--local" ]; then
    local_deploy=true
    target="$2"
elif [ "$#" -eq 1 ]; then
    target="$1"
else
    usage >&2
    exit 2
fi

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

if [ "$local_deploy" = true ]; then
    if [ ! -f ./set_secret.local.sh ]; then
        echo "Create set_secret.local.sh with the local Mattermost port and admin credentials." >&2
        exit 1
    fi
    source ./set_secret.local.sh

    if [ -z "${MM_LOCAL_PORT:-}" ]; then
        echo "Set MM_LOCAL_PORT in set_secret.local.sh." >&2
        exit 1
    fi
    if [[ ! "$MM_LOCAL_PORT" =~ ^[0-9]{1,5}$ ]]; then
        echo "MM_LOCAL_PORT must be a port number between 1 and 65535." >&2
        exit 2
    fi
    local_port=$((10#$MM_LOCAL_PORT))
    if ((local_port < 1 || local_port > 65535)); then
        echo "MM_LOCAL_PORT must be a port number between 1 and 65535." >&2
        exit 2
    fi
    local_scheme="${MM_LOCAL_SCHEME:-http}"
    if [[ "$local_scheme" != http && "$local_scheme" != https ]]; then
        echo "MM_LOCAL_SCHEME must be either http or https." >&2
        exit 2
    fi
    if [ -n "${MM_LOCAL_CA_CERT:-}" ]; then
        if [ "$local_scheme" != https ]; then
            echo "MM_LOCAL_CA_CERT can only be used with MM_LOCAL_SCHEME=https." >&2
            exit 2
        fi
        if [ ! -r "$MM_LOCAL_CA_CERT" ]; then
            echo "MM_LOCAL_CA_CERT is not readable." >&2
            exit 1
        fi
    fi

    if [ -z "${MM_LOCAL_ADMIN_TOKEN:-}" ] &&
        { [ -z "${MM_LOCAL_ADMIN_USERNAME:-}" ] || [ -z "${MM_LOCAL_ADMIN_PASSWORD:-}" ]; }; then
        echo "Set MM_LOCAL_ADMIN_TOKEN or both MM_LOCAL_ADMIN_USERNAME and MM_LOCAL_ADMIN_PASSWORD in set_secret.local.sh." >&2
        exit 1
    fi

    export MM_ADMIN_TOKEN="${MM_LOCAL_ADMIN_TOKEN:-}"
    export MM_ADMIN_USERNAME="${MM_LOCAL_ADMIN_USERNAME:-}"
    export MM_ADMIN_PASSWORD="${MM_LOCAL_ADMIN_PASSWORD:-}"
    export MM_LOCAL_CA_CERT="${MM_LOCAL_CA_CERT:-}"
    export MM_SERVICESETTINGS_SITEURL="$local_scheme://localhost:$local_port"
else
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
fi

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
