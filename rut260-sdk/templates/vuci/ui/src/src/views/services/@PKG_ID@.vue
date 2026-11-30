<template>
  <div>
    <tlt-card :title="$t('Status')">
      <code>{{ status }}</code>
      <tlt-button @click="load">{{ $t("Refresh") }}</tlt-button>
    </tlt-card>
    <tlt-card :title="$t('Echo action')">
      <tlt-form-item-input v-model="text" :label="$t('Text')" maxlength="256" />
      <tlt-button @click="echo">{{ $t("Send") }}</tlt-button>
      <p>{{ reply }}</p>
    </tlt-card>
  </div>
</template>

<script>
const unwrap = (res) => res?.data?.data ?? res?.data ?? res ?? {};

export default {
  data() {
    return { status: "-", text: "", reply: "" };
  },
  mounted() {
    this.load();
  },
  methods: {
    async load() {
      try {
        this.status = JSON.stringify(unwrap(await this.$axios.get("/api/@PKG_ID@/status")));
      } catch {
        this.$message.error(this.$t("Failed to load status"));
      }
    },
    async echo() {
      try {
        const res = unwrap(await this.$axios.post("/api/@PKG_ID@/actions/echo", { data: { text: this.text } }));
        this.reply = res.text;
      } catch {
        this.$message.error(this.$t("Action failed"));
      }
    },
  },
};
</script>
