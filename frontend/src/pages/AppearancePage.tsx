import PageHeader from '../components/PageHeader'
import Segmented from '../components/Segmented'
import SettingsTabs from '../components/SettingsTabs'
import { useShell } from '../context/ShellContext'

export default function AppearancePage() {
  const { density, setDensity, theme, setTheme } = useShell()

  return (
    <>
      <SettingsTabs />
      <PageHeader title="Appearance" subtitle="Saved in this browser." />
      <section className="panel" aria-label="Appearance">
        <div className="setting-row">
          <div>
            <h3>Theme</h3>
            <p>Light, dark, or the same as the system.</p>
          </div>
          <Segmented
            label="Color theme"
            value={theme}
            onChange={setTheme}
            options={[
              { value: 'light', label: 'Light' },
              { value: 'dark', label: 'Dark' },
              { value: 'system', label: 'System' },
            ]}
          />
        </div>
        <div className="setting-row">
          <div>
            <h3>Density</h3>
            <p>Compact tightens the padding in tables.</p>
          </div>
          <Segmented
            label="Table density"
            value={density}
            onChange={setDensity}
            options={[
              { value: 'comfort', label: 'Comfort' },
              { value: 'compact', label: 'Compact' },
            ]}
          />
        </div>
      </section>
    </>
  )
}
