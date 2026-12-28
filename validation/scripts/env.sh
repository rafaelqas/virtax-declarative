# Sourced on the server: the run's own key, never printed. The API is reached at a forward on loopback.
export PATH=$HOME/v/bin:$PATH VIRTAX_API=127.0.0.1 VIRTAX_API_KEY=$(cat ~/.vxrun/run) CHECKPOINT_DISABLE=1
