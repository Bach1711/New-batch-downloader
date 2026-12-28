import React from 'react'
import {createRoot} from 'react-dom/client'
import './style.css'
import AppShell from './AppShell'

const container = document.getElementById('root')

const root = createRoot(container!)

root.render(
    <React.StrictMode>
        <AppShell/>
    </React.StrictMode>
)
