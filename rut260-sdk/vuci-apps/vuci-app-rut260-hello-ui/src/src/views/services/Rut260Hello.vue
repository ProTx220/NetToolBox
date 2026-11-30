<template>
  <div>
    <tlt-card :title="$t('Daemon status')">
      <p v-if="error">{{ error }}</p>
      <table v-else class="rut260-hello-status">
        <tr><td>{{ $t("Message") }}</td><td>{{ status.daemon.message }}</td></tr>
        <tr><td>{{ $t("Ticks") }}</td><td>{{ status.daemon.ticks }}</td></tr>
        <tr><td>{{ $t("Running, s") }}</td><td>{{ status.daemon.running_s }}</td></tr>
        <tr><td>{{ $t("Digital input DIN1") }}</td><td>{{ status.io.din1 ?? status.io.error ?? "-" }}</td></tr>
      </table>
      <tlt-button @click="loadStatus">{{ $t("Refresh") }}</tlt-button>
    </tlt-card>

    <tlt-form
      ref="settingsForm"
      :model="settings"
      custom-save
      sid="main"
      :title="$t('Settings (saved to /etc/config/rut260_hello)')"
    >
      <tlt-form-item-input
        v-model="settings.message"
        :label="$t('Message')"
        prop="message"
        maxlength="127"
        required
      />
      <tlt-form-item-input
        v-model="settings.interval"
        :label="$t('Event interval, s')"
        :help="$t('How often the rut260.hello.tick ubus event is sent')"
        prop="interval"
        :rules="validateInterval"
        required
      />
      <tlt-form-model-item :label="$t('Save')" element-id="save">
        <tlt-button @click="save">{{ $t("Save and restart") }}</tlt-button>
      </tlt-form-model-item>
    </tlt-form>

    <tlt-card :title="$t('Runtime only (not saved)')">
      <tlt-form-item-input v-model="runtimeMessage" :label="$t('Message')" maxlength="127" />
      <tlt-button @click="setRuntimeMessage">{{ $t("Send to daemon over ubus") }}</tlt-button>
    </tlt-card>
  </div>
</template>

<script>
// The API answers {"success":true,"data":{...}}. Depending on the vuci-ui-core
// version $axios resolves to the body or to the axios response - accept both.
const unwrap = (res) => res?.data?.data ?? res?.data ?? res ?? {};

export default {
  data() {
    return {
      error: "",
      status: { daemon: {}, io: {} },
      settings: { message: "", interval: "60" },
      runtimeMessage: "",
      timer: null,
    };
  },
  async mounted() {
    await Promise.all([this.loadStatus(), this.loadSettings()]);
    this.timer = setInterval(this.loadStatus, 5000);
  },
  beforeUnmount() {
    clearInterval(this.timer);
  },
  methods: {
    // $axios is preconfigured by vuci-ui-core: base URL, JWT, error toasts.
    async loadStatus() {
      try {
        const data = unwrap(await this.$axios.get("/api/rut260_hello_f/status"));
        this.status = { daemon: data.daemon ?? {}, io: data.io ?? {} };
        this.error = "";
      } catch {
        this.error = this.$t("rut260-hello daemon is not running");
      }
    },
    async loadSettings() {
      try {
        const data = unwrap(await this.$axios.get("/api/rut260_hello_c/config/main"));
        this.settings.message = data.message ?? "";
        this.settings.interval = data.interval ?? "60";
      } catch {
        this.$message.error(this.$t("Failed to load settings"));
      }
    },
    validateInterval(value) {
      const n = Number(value);
      if (Number.isInteger(n) && n >= 1 && n <= 86400) return { isValid: true };
      return { isValid: false, message: this.$t("Integer from 1 to 86400") };
    },
    async save() {
      const result = await this.$refs.settingsForm.validate();
      if (!result.valid) return this.$message.error(this.$t("Some fields are invalid"));
      this.$spin();
      try {
        await this.$axios.put("/api/rut260_hello_c/config/main", {
          data: { message: this.settings.message, interval: String(this.settings.interval) },
        });
        this.$message.success(this.$t("Saved"));
        setTimeout(this.loadStatus, 1500);
      } catch {
        this.$message.error(this.$t("Failed to save settings"));
      } finally {
        this.$spin(false);
      }
    },
    async setRuntimeMessage() {
      try {
        await this.$axios.post("/api/rut260_hello_f/actions/set_message", {
          data: { message: this.runtimeMessage },
        });
        await this.loadStatus();
      } catch {
        this.$message.error(this.$t("Failed to set message"));
      }
    },
  },
};
</script>

<style scoped>
.rut260-hello-status td {
  padding: 4px 16px 4px 0;
}
</style>
