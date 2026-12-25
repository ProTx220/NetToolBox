<script lang="ts">
  // The "Live jack" mark (branding/nettoolbox-symbol-small-color.svg: the cut for small sizes).
  let { size = 20 }: { size?: number } = $props()
</script>

<svg width={size} height={size} viewBox="0 0 256 256" aria-hidden="true">
  <path
    fill="#1FA2B3"
    fill-rule="evenodd"
    d="M56 16h144a40 40 0 0 1 40 40v144a40 40 0 0 1-40 40H56a40 40 0 0 1-40-40V56a40 40 0 0 1 40-40ZM52 100h152v60h-44v40H96v-40H52ZM164 44h32a8 8 0 0 1 8 8v16a8 8 0 0 1-8 8h-32a8 8 0 0 1-8-8V52a8 8 0 0 1 8-8Z"
  />
</svg>
